// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/storage"
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRegistrationLoginFormsAndCredentialRedaction(t *testing.T) {
	s, err := storage.Open(filepath.Join(t.TempDir(), "accounts.db"), bytes.Repeat([]byte{10}, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var logs bytes.Buffer
	h := Handler{accounts.Service{Repo: s}, Config{AppCode: "_SR", Servers: []Server{{ID: 1, PublicURL: "http://game.invalid"}}}, slog.New(slog.NewJSONHandler(&logs, nil))}
	post := func(path string, form url.Values) map[string]any {
		r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil {
			t.Fatal("non-JSON response")
		}
		return out
	}
	form := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "market": {"1"}, "platform": {"1"}, "srv_id": {"1"}, "device_id": {"same-device"}, "extra_data": {"{}"}}
	registered := post("/v2/account/RegisterGuest", form)
	if registered["result_code"] != float64(1) {
		t.Fatal(registered)
	}
	data := registered["ret_data"].(map[string]any)
	id := uint32(data["pvid"].(float64))
	vs := data["vs_token"].(string)
	otp := data["otp"].(string)
	form.Set("pvid", strconv.FormatUint(uint64(id), 10))
	form.Set("vs_token", vs)
	form.Set("is_over_write", "\x00")
	logged := post("/v2/account/Login", form)
	if logged["result_code"] != float64(1) || logged["ret_data"].(map[string]any)["otp"] == otp || logged["ret_data"].(map[string]any)["vs_token"] != vs {
		t.Fatal("login did not rotate OTP while preserving login credential")
	}
	form.Set("vs_token", "bad")
	failed := post("/v2/account/Login", form)
	if failed["result_code"] != float64(2005) {
		t.Fatal("wrong credential accepted")
	}
	form.Set("vs_token", vs)
	form.Add("vs_token", "second-value")
	if post("/v2/account/Login", form)["result_code"] != float64(2) {
		t.Fatal("duplicate scalar accepted")
	}
	for _, secret := range []string{vs, otp, "same-device"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("credential/device leaked to logs")
		}
	}
}
