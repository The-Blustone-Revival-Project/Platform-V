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
	puts, deletes       int
}

func (p *photoPublisher) Put(_ context.Context, _ string, path string) error {
	p.puts++
	if _, err := os.Stat(path); err != nil {
		return err
	}
	if p.failPut {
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
	if !strings.HasPrefix(previous, s.ProfileOrigin+"/profiles/") || p.puts != 1 {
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
	if err := s.RefreshPhoto(ctx, "2001", strings.Repeat("c", 32), client); err != nil {
		t.Fatal(err)
	}
	p.failDelete = true
	if err := s.CleanPhotos(ctx); err == nil {
		t.Fatal("failed blob deletion accepted")
	}
	p.failDelete = false
	if err := s.CleanPhotos(ctx); err != nil {
		t.Fatal(err)
	}
	if p.deletes < 2 {
		t.Fatal("blob deletion was not retried")
	}
	if s.profileURL(Identity{}) != "https://profiles.example.com/profiles/default-v1.png" {
		t.Fatal("default origin not applied")
	}
}
