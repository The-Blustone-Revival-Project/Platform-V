// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/region"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRegistrationLoginFormsAndCredentialRedaction(t *testing.T) {
	s, err := storage.Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{10}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var logs bytes.Buffer
	h := Handler{Service: accounts.Service{Repo: s}, Config: Config{AppCode: "_SR", DefaultProfileURL: "https://accounts.invalid/profiles/default-v1.png", Servers: []Server{{ID: 1, PublicURL: "http://game.invalid", ResourceVersion: 77}}}, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	now := time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)
	h.Service.Now = func() time.Time { return now }
	lookups := 0
	h.EstimateZone = func(addr netip.Addr) string {
		if addr.String() != "2001:db8::a" {
			t.Fatal("unexpected address")
		}
		lookups++
		if lookups == 1 {
			return "Asia/Tokyo"
		}
		return "Europe/Paris"
	}
	post := func(path string, form url.Values) map[string]any {
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		authenticateAdapter(&h, r)
		r.Header.Set("X-Blustone-Client-IP", "2001:db8::a")
		h.ServeHTTP(w, r)
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal("non-JSON response")
		}
		return out
	}
	form := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "market": {"1"}, "platform": {"1"}, "srv_id": {"1"}, "device_id": {"same-device"}, "extra_data": {"{}"}}
	form.Set("extra_data", "{\"locale\":\"en_CA\"}")
	registered := post("/v2/account/RegisterGuest", form)
	if registered["result_code"] != float64(1) {
		t.Fatal(registered)
	}
	data := registered["ret_data"].(map[string]any)
	if data["profile_url"] != "https://accounts.invalid/profiles/default-v1.png" {
		t.Fatal("guest default photo omitted")
	}
	if data["new_res_ver"] != float64(77) {
		t.Fatal("registration lost selected world resource version")
	}
	id := uint32(data["pvid"].(float64))
	vs := data["vs_token"].(string)
	otp := data["otp"].(string)
	form.Set("pvid", strconv.FormatUint(uint64(id), 10))
	form.Set("vs_token", vs)
	form.Set("is_over_write", "\x00")
	form.Set("res_ver", "123")
	form.Set("extra_data", "{\"locale\":\"en_US\"}")
	logged := post("/v2/account/Login", form)
	if data["country_code"] != "" || logged["ret_data"].(map[string]any)["country_code"] != "" {
		t.Fatal("registration or token login exposed a country")
	}
	if err := s.Transaction(t.Context(), func(tx *sql.Tx) error {
		p, e := region.Load(t.Context(), tx, id, now)
		if p.Country != "" || p.Changed || p.Active.Offset.V != 540 || p.Pending.Offset.V != 60 || p.Pending.ChangeAt == 0 || p.Mode != "automatic" || !p.Started {
			t.Fatalf("unexpected guest schedule %+v", p)
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if logged["result_code"] != float64(1) || logged["ret_data"].(map[string]any)["otp"] == otp || logged["ret_data"].(map[string]any)["vs_token"] != vs {
		t.Fatal("login did not rotate OTP while preserving login credential")
	}
	if logged["ret_data"].(map[string]any)["new_res_ver"] != float64(77) {
		t.Fatal("login echoed installed version instead of selected world requirement")
	}
	form.Set("vs_token", "bad")
	failed := post("/v2/account/Login", form)
	if failed["result_code"] != float64(2028) {
		t.Fatal("wrong credential accepted")
	}
	form.Set("vs_token", vs)
	form.Add("vs_token", "second-value")
	if post("/v2/account/Login", form)["result_code"] != float64(2) {
		t.Fatal("duplicate scalar accepted")
	}
	if lookups != 2 {
		t.Fatal("failed credentials or duplicate input used IP lookup", lookups)
	}
	for _, secret := range []string{vs, otp, "same-device", "2001:db8::a", "en_CA"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("credential/device leaked to logs")
		}
	}
}

// Faults are injected at repository boundaries to exercise real handler failures,
// including registration before an identity exists and login after OTP issuance.
type failureRepo struct {
	accounts.Repository
	insertErr, lookupErr error
	frozen               bool
	inserts, rotations   int
}

func (r *failureRepo) Insert(ctx context.Context, v accounts.Record) error {
	r.inserts++
	if r.insertErr != nil {
		return r.insertErr
	}
	return r.Repository.Insert(ctx, v)
}
func (r *failureRepo) Lookup(ctx context.Context, id uint32) (accounts.Record, error) {
	if r.lookupErr != nil {
		return accounts.Record{}, r.lookupErr
	}
	v, e := r.Repository.Lookup(ctx, id)
	v.Frozen = r.frozen
	return v, e
}
func (r *failureRepo) RotateOTP(ctx context.Context, v accounts.Record) error {
	r.rotations++
	return r.Repository.RotateOTP(ctx, v)
}
func TestAccountFailureContracts(t *testing.T) {
	for _, name := range []string{"unavailable_register", "unavailable_login", "registry_failure", "registration_storage", "login_storage", "frozen", "wrong_credential", "cold_wrong_credential", "malformed_identity", "duplicate_credential", "profile_failure", "sns_failure"} {
		t.Run(name, func(t *testing.T) {
			store, e := storage.Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{4}, 32))
			if e != nil {
				t.Fatal(e)
			}
			defer store.Close()
			ctx := context.Background()
			svc := accounts.Service{Repo: store}
			guest, e := svc.Register(ctx, "_SR")
			if e != nil {
				t.Fatal(e)
			}
			repo := &failureRepo{Repository: store}
			var logs bytes.Buffer
			h := Handler{Service: accounts.Service{Repo: repo}, Config: Config{AppCode: "_SR", Servers: []Server{{ID: 1, PublicURL: "https://game.invalid"}}}, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
			form := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "platform": {"1"}, "srv_id": {"1"}, "pvid": {strconv.FormatUint(uint64(guest.Account.PVID), 10)}, "vs_token": {guest.VSToken}}
			route := "/v2/account/Login"
			want := 3
			wantID := true
			preIssuance := true
			switch name {
			case "unavailable_register":
				route = "/v2/account/RegisterGuest"
				form.Set("srv_id", "99")
				wantID = false
			case "unavailable_login":
				form.Set("srv_id", "99")
			case "registry_failure":
				want = 14
				h.ServerLookup = func(context.Context, int32) (Server, bool, error) { return Server{}, false, errors.New("offline") }
			case "registration_storage":
				route = "/v2/account/RegisterGuest"
				want = 14
				wantID = false
				repo.insertErr = errors.New("offline")
			case "login_storage":
				want = 14
				repo.lookupErr = errors.New("offline")
			case "frozen":
				repo.frozen = true
			case "wrong_credential", "cold_wrong_credential":
				want = 2028
				if name == "cold_wrong_credential" {
					form.Set("srv_id", "0")
					h.ColdWorld = func(context.Context, uint32, string) (int32, error) {
						t.Fatal("invalid saved credential reached world selection")
						return 0, nil
					}
				}
				form.Set("vs_token", "wrong")
			case "malformed_identity":
				want = 2
				wantID = false
				form.Set("pvid", "invalid")
			case "duplicate_credential":
				want = 2
				wantID = false
				form.Add("vs_token", "second")
			case "profile_failure":
				want = 14
				preIssuance = false
				h.ProfileURL = func(context.Context, uint32) (string, error) { return "", errors.New("offline") }
			case "sns_failure":
				want = 14
				preIssuance = false
				h.SNSList = func(context.Context, uint32) (map[string]string, error) { return nil, errors.New("offline") }
			}
			req := httptest.NewRequest("POST", route, strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			authenticateAdapter(&h, req)
			h.ServeHTTP(w, req)
			var out struct {
				Code int            `json:"result_code"`
				Data map[string]any `json:"ret_data"`
			}
			if e = json.Unmarshal(w.Body.Bytes(), &out); e != nil || w.Code != 200 || out.Code != want || out.Data == nil {
				t.Fatalf("bad failure contract: status=%d code=%d dataPresent=%v err=%v", w.Code, out.Code, out.Data != nil, e)
			}
			if wantID {
				if out.Data["pvid"] != float64(guest.Account.PVID) || out.Data["otp"] != invalidClientOTP || out.Data["server_url"] != "" {
					t.Fatal("incorrect denial fields")
				}
			} else if _, exists := out.Data["pvid"]; exists {
				t.Fatal("fabricated or ambiguous identity")
			}
			if _, exists := out.Data["vs_token"]; exists {
				t.Fatal("credential in error payload")
			}
			if strings.Contains(w.Body.String(), guest.VSToken) || strings.Contains(w.Body.String(), guest.OTP) {
				t.Fatal("issued secret leaked")
			}
			if preIssuance && repo.rotations != 0 {
				t.Fatal("denied request rotated OTP")
			}
			if name == "unavailable_register" && repo.inserts != 0 {
				t.Fatal("unavailable server created account")
			}
			if !strings.Contains(logs.String(), `"result_code":`+strconv.Itoa(want)) {
				t.Fatal("logged result differs from wire result")
			}
		})
	}
}
