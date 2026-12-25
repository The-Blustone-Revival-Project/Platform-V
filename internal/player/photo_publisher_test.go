// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

type photoPublisher struct {
	failPut, failDelete bool
	failAtPut           int
	puts, deletes       int
}

func (p *photoPublisher) Put(_ context.Context, _ string, path string) error {
	p.puts++
	if _, err := os.Stat(path); err != nil {
		return err
	}
	if p.failPut || p.puts == p.failAtPut {
		return errors.New("storage unavailable")
	}
	return nil
}
func (p *photoPublisher) Delete(_ context.Context, _ string) error {
	p.deletes++
	if p.failDelete {
		return errors.New("storage unavailable")
	}
	return nil
}
func TestExternalPhotoOriginAndPublicationFailure(t *testing.T) {
	s := fixture(t)
	s.ProfileOrigin = "https://profiles.example.com"
	p := &photoPublisher{}
	s.PhotoPublisher = p
	ctx := context.Background()
	v := link(t, s, "2001")
	var data bytes.Buffer
	_ = png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 32, 32)))
	client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data.Bytes()))}, nil
	})}
	if err := s.RefreshPhoto(ctx, "2001", strings.Repeat("a", 32), client); err != nil {
		t.Fatal(err)
	}
	previous, _ := s.ProfileURL(ctx, v.PVID)
	if !strings.HasPrefix(previous, s.ProfileOrigin+"/profiles/") || p.puts != 2 {
		t.Fatal(previous, p.puts)
	}
	p.failPut = true
	if err := s.RefreshPhoto(ctx, "2001", strings.Repeat("b", 32), client); err == nil {
		t.Fatal("failed upload accepted")
	}
	actual, _ := s.ProfileURL(ctx, v.PVID)
	if actual != previous {
		t.Fatal("failed upload changed active URL")
	}
	p.failPut = false
	// The first object has reached storage when the second upload fails.
	// A timeout leaves the second object's status uncertain. Roll back both.
	prior, _ := s.Linked(ctx, "2001")
	p.failAtPut = p.puts + 2
	beforeDeletes := p.deletes
	if err := s.RefreshPhoto(ctx, "2001", strings.Repeat("b", 32), client); err == nil {
		t.Fatal("accepted an incomplete pair")
	}
	after, err := s.Linked(ctx, "2001")
	if err != nil || after.Photo != prior.Photo || after.Photo512 != prior.Photo512 ||
		after.PhotoRevision != prior.PhotoRevision || after.AvatarHash != prior.AvatarHash || p.deletes != beforeDeletes+2 {
		t.Fatal("partial publication did not roll back", err)
	}
	if files, err := os.ReadDir(s.PhotoDir); err != nil || len(files) != 2 {
		t.Fatal("staged files survived rollback", err)
	}
	if err := s.RefreshPhoto(ctx, "2001", strings.Repeat("c", 32), client); err != nil {
		t.Fatal(err)
	}
	p.failDelete = true
	beforeDeletes = p.deletes
	if err := s.CleanPhotos(ctx); err == nil {
		t.Fatal("failed blob deletion accepted")
	}
	p.failDelete = false
	if err := s.CleanPhotos(ctx); err != nil {
		t.Fatal(err)
	}
	if p.deletes != beforeDeletes+3 {
		t.Fatal("expected one failed deletion and cleanup of both old blobs")
	}
	if s.profileURL(Identity{}) != "https://profiles.example.com/profiles/default-v1.png" {
		t.Fatal("default origin not applied")
	}
}
