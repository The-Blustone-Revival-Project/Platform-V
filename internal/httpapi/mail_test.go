// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/storage"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNativeMailEnvelope(t *testing.T) {
	store, err := storage.Open(filepath.Join(t.TempDir(), "mail.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	u, err := (accounts.Service{Repo: store}).Register(accounts.WithServerSelection(t.Context(), 4), "_SR")
	if err != nil {
		t.Fatal(err)
	}
	h := Handler{Mail: &mailbox.Service{Store: store, App: "_SR"}, Config: Config{AppCode: "_SR"}}
	f := url.Values{"pvid": {strconv.FormatUint(uint64(u.Account.PVID), 10)}, "app_ver": {"28010"}, "market": {"1"}, "app_code": {"_SR"}, "otp": {u.OTP}}
	check := func(want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/message/GetReceivedList", strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var v struct {
			Code int            `json:"result_code"`
			Data map[string]any `json:"ret_data"`
		}
		if json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Code != want || v.Data == nil {
			t.Fatal(w.Body.String())
		}
		if want == 1 && v.Data["list"] == nil {
			t.Fatal("missing list")
		}
	}
	check(1)
	f.Set("otp", "bad")
	check(3)
	f.Add("otp", u.OTP)
	check(2)
}
