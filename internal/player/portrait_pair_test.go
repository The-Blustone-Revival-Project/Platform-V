// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"

	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortraitPairFromLegacySyncThroughSignedExport(t *testing.T) {
	s := fixture(t)
	h := Public{Service: s, Discord: &fakeDiscord{}}
	ctx := context.Background()
	s.ProfileOrigin = "https://profiles.example.com"
	v := link(t, s, "2001")
	login, err := s.Accounts.Authenticate(accounts.WithServerSelection(ctx, 9), "_SR", v.PVID, v.Token)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.WebToken(ctx, v.PVID, login.OTP)
	if err != nil {
		t.Fatal(err)
	}
	open := httptest.NewRecorder()
	h.ServeHTTP(open, httptest.NewRequest("GET", s.PublicURL+"/web/account?web_token="+ticket+"&lang=en", nil))
	if open.Code != 303 || len(open.Result().Cookies()) != 1 {
		t.Fatal("web sign-in", open.Code)
	}
	cookie := open.Result().Cookies()[0]
	// Simulate a legacy account. Visiting My Info must not trigger an import.
	hash := strings.Repeat("c", 32)
	old := strings.Repeat("p", 43) + ".png"
	var source bytes.Buffer
	if err = png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 100, 100))); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.PhotoDir, old), source.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.change(ctx, func(st *State, _ *sql.Tx) error {
		link := st.Links["2001"]
		link.Photo, link.AvatarHash = old, hash
		st.Links["2001"] = link
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	myInfo := func() string {
		t.Helper()
		w := browserRequest(h, "GET", "/web-api/me", nil, cookie, "", s.PublicURL)
		var me struct {
			URL string `json:"profile_url"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &me) != nil || me.URL == "" {
			t.Fatal("My Info did not return a photo", w.Code)
		}
		return me.URL
	}
	if myInfo() != s.ProfileOrigin+"/profiles/"+old {
		t.Fatal("legacy photo lost before sync")
	}
	// A one-pixel detail distinguishes the source from an enlarged thumbnail.
	src := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	detail := color.NRGBA{200, 100, 50, 192}
	src.SetNRGBA(51, 79, detail)
	source.Reset()
	if err = png.Encode(&source, src); err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(source.Bytes()))}, nil
	})}
	if err = s.RefreshPhoto(ctx, "2001", hash, client); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("expected one download despite the unchanged legacy hash", calls)
	}
	link, err := s.Linked(ctx, "2001")
	if err != nil || link.PhotoRevision != 1 || link.Photo == old || link.Photo512 == link.Photo ||
		!photoPattern.MatchString(link.Photo) || !photoPattern.MatchString(link.Photo512) {
		t.Fatal("expected two opaque filenames on one revision", err)
	}
	if err = s.CleanPhotos(ctx); err != nil {
		t.Fatal(err)
	}
	small, err := s.ProfileURL(ctx, v.PVID)
	if err != nil || small != s.ProfileOrigin+"/profiles/"+link.Photo {
		t.Fatal("unexpected game URL", err)
	}
	validation, err := s.ResolvePlayerContext(ctx, v.PVID, login.OTP, 9, "", true)
	if err != nil || validation.ProfileURL != small {
		t.Fatal("game validation URL changed", err)
	}
	large := myInfo()
	if large != s.ProfileOrigin+"/profiles/"+link.Photo512 {
		t.Fatal("My Info did not select the large photo")
	}
	fetch := func(url string, size int) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServePhoto(w, httptest.NewRequest(http.MethodGet, url, nil))
		raw := w.Body.Bytes()
		img, e := png.Decode(bytes.NewReader(raw))
		if e != nil || w.Code != 200 || img.Bounds().Size() != image.Pt(size, size) {
			t.Fatal(size, w.Code, e)
		}
		if size == 512 && color.NRGBAModel.Convert(img.At(51, 79)) != detail {
			t.Fatal("lost source detail")
		}
		return raw
	}
	smallPNG, largePNG := fetch(small, 100), fetch(large, 512)
	signer, pub := exportSigner(t)
	s.ExportSigner = signer
	if err = s.change(ctx, func(st *State, tx *sql.Tx) error {
		signed, e := s.pvBrowserExport(ctx, tx, st, v.PVID)
		if e != nil {
			return e
		}
		_, _, e = verifyDelivery(signed, pub, s.PublicURL)
		data := member(t, signed, "Platform/Account.json")
		if e != nil {
			return e
		}
		var payload struct {
			Small    []byte `json:"profile_photo_png_base64"`
			Large    []byte `json:"profile_photo_512_png_base64"`
			SmallURL string `json:"profile_url"`
			LargeURL string `json:"profile_url_512"`
		}
		if e = json.Unmarshal(data, &payload); e != nil {
			return e
		}
		if payload.SmallURL != small || payload.LargeURL != large || len(payload.Small)+len(payload.Large) != 0 || !bytes.Equal(member(t, signed, "Platform/Profile/Avatar.png"), smallPNG) || !bytes.Equal(member(t, signed, "Platform/Profile/Avatar-512.png"), largePNG) {
			t.Error("signed export does not match delivered images")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(s.PhotoDir, link.Photo512)); err != nil {
		t.Fatal(err)
	}
	if myInfo() != small {
		t.Fatal("missing large copy should fall back to the small copy")
	}
	if err = s.RefreshPhoto(ctx, "2001", hash, client); err != nil || calls != 2 || myInfo() == small {
		t.Fatal("missing copy was not repaired", err)
	}
}
