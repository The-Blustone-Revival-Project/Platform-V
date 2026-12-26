// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/observability"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeviceAnalyticsOnlySuccessfulAccountsAndFailureIsolated(t *testing.T) {
	store, e := storage.Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{3}, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	var logs bytes.Buffer
	log, _ := observability.Logger(&logs, "debug")
	calls := 0
	h := Handler{Service: accounts.Service{Repo: store}, Config: Config{AppCode: "_SR", Servers: []Server{{ID: 1, PublicURL: "https://game.invalid"}}}, Log: log,
		DeviceObservation: func(ctx context.Context, id, extra string) error {
			calls++
			if id != "device-private-canary" || extra != `{"os_type":"Android"}` {
				t.Fatal("wrong observation input")
			}
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing bounded deadline")
			}
			return errors.New("private collector error must not enter logs")
		}}
	form := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "platform": {"1"}, "srv_id": {"1"}, "device_id": {"device-private-canary"}, "extra_data": {`{"os_type":"Android"}`}}
	post := func(path string) map[string]any {
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		authenticateAdapter(&h, r)
		observability.New(log).Wrap("native", h).ServeHTTP(w, r)
		var data map[string]any
		if e := json.Unmarshal(w.Body.Bytes(), &data); e != nil {
			t.Fatal(e)
		}
		return data
	}
	registered := post("/v2/account/RegisterGuest")
	if registered["result_code"] != float64(1) || calls != 1 {
		t.Fatal("analytics failure affected registration")
	}
	data := registered["ret_data"].(map[string]any)
	id, _ := json.Marshal(data["pvid"])
	form.Set("pvid", string(id))
	form.Set("vs_token", data["vs_token"].(string))
	if post("/v2/account/Login")["result_code"] != float64(1) || calls != 2 {
		t.Fatal("vs_token login not observed")
	}
	form.Set("vs_token", "wrong-token")
	if post("/v2/account/Login")["result_code"] == float64(1) || calls != 2 {
		t.Fatal("failed authentication observed")
	}
	form.Set("srv_id", "99")
	post("/v2/account/RegisterGuest")
	if calls != 2 {
		t.Fatal("denied server observed")
	}
	if strings.Count(logs.String(), `"account_created":1`) != 1 || strings.Contains(logs.String(), "discord_linked") {
		t.Fatal("only the successful registration should count as a new guest")
	}
	for _, v := range []string{"device-private-canary", "private collector error", data["vs_token"].(string), data["otp"].(string)} {
		if strings.Contains(logs.String(), v) {
			t.Fatal("private observation entered logs")
		}
	}
}
