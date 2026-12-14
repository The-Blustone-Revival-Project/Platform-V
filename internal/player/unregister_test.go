// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func unregisterCall(t *testing.T, s *Service, form url.Values) int {
	t.Helper()
	r := httptest.NewRequest("POST", "/account/Unregister", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.UnregisterHandler(w, r)
	var result struct {
		Code int            `json:"result_code"`
		Data map[string]any `json:"ret_data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || result.Data == nil {
		t.Fatalf("invalid response: %d %s", w.Code, w.Body.String())
	}
	return result.Code
}

func TestNativeUnregisterGuestAndLinked(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(strconv.FormatBool(linked), func(t *testing.T) {
			s := fixture(t)
			ctx := context.Background()
			login, err := s.Accounts.Register(ctx, "_SR")
			if err != nil {
				t.Fatal(err)
			}
			if linked {
				v := link(t, s, "2001")
				login, err = s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token)
				if err != nil {
					t.Fatal(err)
				}
			}
			id := login.Account.PVID
			form := url.Values{"app_code": {"_SR"}, "pvid": {strconv.FormatUint(uint64(id), 10)}, "otp": {login.OTP}}
			form.Set("otp", "wrong")
			if code := unregisterCall(t, s, form); code != 3 {
				t.Fatal(code)
			}
			if err := s.Accounts.ValidateOTP(ctx, "_SR", id, login.OTP); err != nil {
				t.Fatal("failed deletion mutated credentials", err)
			}
			form.Set("otp", login.OTP)
			form["pvid"] = append(form["pvid"], form.Get("pvid"))
			if code := unregisterCall(t, s, form); code != 2 {
				t.Fatal(code)
			}
			form.Set("pvid", strconv.FormatUint(uint64(id), 10))
			if code := unregisterCall(t, s, form); code != 1 {
				t.Fatal(code)
			}
			if err := s.Accounts.ValidateOTP(ctx, "_SR", id, login.OTP); !errors.Is(err, accounts.ErrCredentials) {
				t.Fatal("deleted OTP accepted", err)
			}
			if _, err := s.Accounts.Authenticate(ctx, "_SR", id, login.VSToken); err == nil {
				t.Fatal("deleted login accepted")
			}
			if code := unregisterCall(t, s, form); code != 3 {
				t.Fatal("duplicate deletion", code)
			}
			if err := s.change(ctx, func(st *State, tx *sql.Tx) error {
				var count int
				if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM reserved_pvids WHERE pvid=?", id).Scan(&count); err != nil {
					return err
				}
				if count != 1 {
					t.Fatal("PVID reservation lost")
				}
				for _, v := range st.Links {
					if v.PVID == id {
						t.Fatal("link retained")
					}
				}
				found := false
				for _, r := range st.Requests {
					if r.PVID == id && r.Kind == "deletion" {
						found = true
					}
				}
				if !found {
					t.Fatal("durable deletion request missing")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := s.CompleteDeletions(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNativeUnregisterLastOwnerAndExpiredOTP(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "1001")
	login, err := s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Unregister(ctx, v.PVID, login.OTP); err == nil {
		t.Fatal("last owner deletion accepted")
	}
	if err := s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, login.OTP); err != nil {
		t.Fatal("last owner rejection mutated account", err)
	}
	guest, err := s.Accounts.Register(ctx, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	now := s.now().Add(accounts.OTPLifetime)
	s.Now = func() time.Time { return now }
	if err := s.Unregister(ctx, guest.Account.PVID, guest.OTP); !errors.Is(err, accounts.ErrCredentials) {
		t.Fatal("expired OTP accepted", err)
	}
}

func TestNativeUnregisterRollsBackOnStorageFailure(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	login, err := s.Accounts.Authenticate(ctx, "_SR", v.PVID, v.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `CREATE TRIGGER reject_account_delete BEFORE DELETE ON accounts BEGIN SELECT RAISE(ABORT,'simulated storage failure'); END`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Unregister(ctx, v.PVID, login.OTP); err == nil {
		t.Fatal("storage failure ignored")
	}
	if err := s.Accounts.ValidateOTP(ctx, "_SR", v.PVID, login.OTP); err != nil {
		t.Fatal("failed transaction erased credentials", err)
	}
	if _, err := s.Linked(ctx, "2001"); err != nil {
		t.Fatal("failed transaction erased link", err)
	}
	if err := s.change(ctx, func(st *State, _ *sql.Tx) error {
		if len(st.Requests) != 0 {
			t.Fatal("failed transaction left a deletion job or notice")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
