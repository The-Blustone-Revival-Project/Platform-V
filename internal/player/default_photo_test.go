// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/avatar"
	"blustone-platformv/internal/registry"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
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

func TestSharedDefaultSurvivesRefreshDeletionAndCleanup(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	guest, e := s.Accounts.Register(accounts.WithServerSelection(ctx, 4), "_SR")
	if e != nil {
		t.Fatal(e)
	}
	shared := s.PublicURL + avatar.Path
	if url, e := s.ProfileURL(ctx, guest.Account.PVID); e != nil || url != shared {
		t.Fatal(url, e)
	}
	validated, e := s.ResolvePlayerContext(ctx, guest.Account.PVID, guest.OTP, 4, "", true)
	if e != nil || validated.ProfileURL != shared {
		t.Fatal(validated, e)
	}
	checkShared := func() {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServePhoto(w, httptest.NewRequest("GET", avatar.Path, nil))
		if w.Code != 200 || fmt.Sprintf("%x", sha256.Sum256(w.Body.Bytes())) != "915a3178fa036c7859a39d6bb3b98a806c3aab6786919efc3bcc8f6243dca1e0" {
			t.Fatal("shared default was lost")
		}
	}
	checkShared()
	v := link(t, s, "2001")
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 32, 32)))
	paths := []string{}
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "cdn.discordapp.com" {
			t.Fatal(r.URL)
		}
		paths = append(paths, r.URL.Path)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(encoded.Bytes()))}, nil
	})}
	if e = s.RefreshPhoto(ctx, "2001", strings.Repeat("a", 32), client); e != nil {
		t.Fatal(e)
	}
	first, _ := s.ProfileURL(ctx, v.PVID)
	if first == shared {
		t.Fatal("Discord photo not selected")
	}
	if e = s.RefreshPhoto(ctx, "2001", strings.Repeat("b", 32), client); e != nil {
		t.Fatal(e)
	}
	second, _ := s.ProfileURL(ctx, v.PVID)
	if second == first || second == shared {
		t.Fatal("changed photo reused its URL")
	}
	if e = s.RefreshPhoto(ctx, "2001", "", client); e != nil {
		t.Fatal(e)
	}
	third, _ := s.ProfileURL(ctx, v.PVID)
	if third == shared || third == second || paths[len(paths)-1] != "/embed/avatars/0.png" {
		t.Fatal("Discord default not copied", paths)
	}
	if e = s.CleanPhotos(ctx); e != nil {
		t.Fatal(e)
	}
	checkShared()
	command(t, s, "2001", "delete-photo-owner", func(st *State, tx *sql.Tx) (any, error) {
		return s.DataRequest(ctx, tx, st, "2001", "deletion", v.PVID, registry.State{})
	})
	if e = runDeletionJobs(ctx, s); e != nil {
		t.Fatal(e)
	}
	if e = s.CleanPhotos(ctx); e != nil {
		t.Fatal(e)
	}
	if entries, err := os.ReadDir(s.PhotoDir); err != nil || len(entries) != 0 {
		t.Fatal("deleted account left portrait files", entries, err)
	}
	checkShared()
	if url, e := s.ProfileURL(ctx, guest.Account.PVID); e != nil || url != shared {
		t.Fatal(url, e)
	}
	future, e := s.Accounts.Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	if url, e := s.ProfileURL(ctx, future.Account.PVID); e != nil || url != shared {
		t.Fatal("future guest lost default", url, e)
	}
}

func TestFailedPhotoRefreshKeepsPreviousCopy(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 32, 32)))
	good := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(encoded.Bytes()))}, nil
	})}
	if e := s.RefreshPhoto(ctx, "2001", strings.Repeat("a", 32), good); e != nil {
		t.Fatal(e)
	}
	previous, _ := s.ProfileURL(ctx, v.PVID)
	failing := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("unavailable"))}, nil
	})}
	if e := s.RefreshPhoto(ctx, "2001", "", failing); e == nil {
		t.Fatal("failed fetch succeeded")
	}
	if url, e := s.ProfileURL(ctx, v.PVID); e != nil || url != previous {
		t.Fatal("failed refresh discarded previous copy", url, e)
	}
	identity, _ := s.Linked(ctx, "2001")
	if e := os.Remove(filepath.Join(s.PhotoDir, identity.Photo)); e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	s.ServePhoto(w, httptest.NewRequest("GET", "/profiles/"+identity.Photo, nil))
	if w.Code != 200 || fmt.Sprintf("%x", sha256.Sum256(w.Body.Bytes())) != "915a3178fa036c7859a39d6bb3b98a806c3aab6786919efc3bcc8f6243dca1e0" {
		t.Fatal("missing copy did not fall back")
	}
	if e := s.RefreshPhoto(ctx, "2001", strings.Repeat("a", 32), good); e != nil {
		t.Fatal(e)
	}
	repaired, _ := s.ProfileURL(ctx, v.PVID)
	if repaired == previous {
		t.Fatal("missing photo was not repaired with a new URL")
	}
	other := link(t, s, "2002")
	if e := s.RefreshPhoto(ctx, "2002", "", failing); e == nil {
		t.Fatal("failed initial refresh succeeded")
	}
	if url, e := s.ProfileURL(ctx, other.PVID); e != nil || url != s.PublicURL+avatar.Path {
		t.Fatal(url, e)
	}
}

func TestNativePortraitSizeAndUnchangedDiscordHash(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "2001")
	hash := strings.Repeat("b", 32)
	src := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for i := range src.Pix {
		src.Pix[i] = 255
	}
	var data bytes.Buffer
	if err := png.Encode(&data, src); err != nil {
		t.Fatal(err)
	}
	calls := 0
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("size") != "512" {
			t.Fatal("expected one high-resolution source", r.URL)
		}
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data.Bytes()))}, nil
	})}
	if err := s.RefreshPhoto(ctx, "2001", hash, client); err != nil {
		t.Fatal(err)
	}
	url, err := s.ProfileURL(ctx, v.PVID)
	if err != nil || strings.HasSuffix(url, avatar.Path) {
		t.Fatal("expected a custom portrait URL", url, err)
	}
	w := httptest.NewRecorder()
	s.ServePhoto(w, httptest.NewRequest(http.MethodGet, url, nil))
	got, err := png.Decode(w.Body)
	if err != nil || got.Bounds() != image.Rect(0, 0, 100, 100) || color.RGBAModel.Convert(got.At(50, 50)) != (color.RGBA{255, 255, 255, 255}) {
		t.Fatal("expected the player's 100x100 PNG", err)
	}
	if err := s.RefreshPhoto(ctx, "2001", hash, client); err != nil {
		t.Fatal(err)
	}
	if again, err := s.ProfileURL(ctx, v.PVID); err != nil || again != url || calls != 1 {
		t.Fatal("unchanged compatible photo was republished", calls, err)
	}
}

func TestLegacyDiscordDefaultAvatar(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	_, e := s.Complete(ctx, Attempt{}, DiscordUser{ID: "2003", Discriminator: "1234"})
	if e != nil {
		t.Fatal(e)
	}
	var encoded bytes.Buffer
	_ = png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 32, 32)))
	client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/embed/avatars/4.png" {
			t.Fatal(r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(encoded.Bytes()))}, nil
	})}
	if e = s.RefreshPhoto(ctx, "2003", "", client); e != nil {
		t.Fatal(e)
	}
}
