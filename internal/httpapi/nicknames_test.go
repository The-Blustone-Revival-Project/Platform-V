// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/storage"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNativeConfirmNicknameContract(t *testing.T) {
	s, e := storage.Open(filepath.Join(t.TempDir(), "a.db"), bytes.Repeat([]byte{3}, 32))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	svc := accounts.Service{Repo: s}
	a, _ := svc.Register(context.Background(), "_SR")
	b, _ := svc.Register(context.Background(), "_SR")
	h := Handler{Service: svc, Config: Config{AppCode: "_SR", Servers: []Server{{ID: 1, PublicURL: "https://game.invalid"}}}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Nicknames: nicknames.New([]string{"bone"}, []string{"Lantern"}), ConfirmName: s.ConfirmNickname, NameConfirmed: s.NicknameConfirmed}
	post := func(id uint32, otp, name string) int {
		t.Helper()
		f := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "platform": {"1"}, "pvid": {strconv.FormatUint(uint64(id), 10)}, "otp": {otp}, "nick_name": {name}}
		r := httptest.NewRequest("POST", "/account/ConfirmNickname", strings.NewReader(f.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		authenticateAdapter(&h, r)
		h.ServeHTTP(w, r)
		var v struct {
			Code int `json:"result_code"`
		}
		if json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatal(w.Body.String())
		}
		return v.Code
	}
	if code := post(a.Account.PVID, "bad", "Test"); code != 3 {
		t.Fatal(code)
	}
	if code := post(a.Account.PVID, a.OTP, "BoneHunter"); code != 2011 {
		t.Fatal(code)
	}
	for name, want := range map[string]int{"X": 2011, "abcdefghijklm": 2012, "Two Names": 2025, "Hidden\u200b": 2026, "Fox]": 2017, "F［ox": 2017} {
		if code := post(a.Account.PVID, a.OTP, name); code != want {
			t.Fatalf("%q got %d want %d", name, code, want)
		}
	}
	if code := post(a.Account.PVID, a.OTP, "Lantern"); code != 2017 {
		t.Fatal(code)
	}
	if code := post(a.Account.PVID, a.OTP, "Café"); code != 1 {
		t.Fatal(code)
	}
	if code := post(b.Account.PVID, b.OTP, "CAFE\u0301"); code != 2017 {
		t.Fatal(code)
	}
	if code := post(a.Account.PVID, a.OTP, "Another"); code != 2027 {
		t.Fatal(code)
	}
	if code := post(a.Account.PVID, a.OTP, "CAFÉ"); code != 1 {
		t.Fatal(code)
	}

	loginForm := url.Values{"app_code": {"_SR"}, "app_ver": {"2.8.0.1"}, "platform": {"1"}, "srv_id": {"1"}, "pvid": {strconv.FormatUint(uint64(a.Account.PVID), 10)}, "vs_token": {a.VSToken}}
	r := httptest.NewRequest("POST", "/v2/account/Login", strings.NewReader(loginForm.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	authenticateAdapter(&h, r)
	h.ServeHTTP(w, r)
	var login struct {
		Code int `json:"result_code"`
		Data struct {
			Name      string `json:"nick_name"`
			Confirmed int    `json:"nickname_confirm"`
		} `json:"ret_data"`
	}
	if e = json.Unmarshal(w.Body.Bytes(), &login); e != nil || login.Code != 1 || login.Data.Name != "Café" || login.Data.Confirmed != 1 {
		t.Fatal(w.Body.String(), e)
	}
	if code := post(a.Account.PVID, a.OTP, "Café"); code != 3 {
		t.Fatal("rotated OTP accepted", code)
	}
}
