// SPDX-License-Identifier: GPL-3.0-only
package blobphotos

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestManagedIdentityPublicationAndRemoval(t *testing.T) {
	s, err := New("https://photos.blob.core.windows.net/profiles")
	if err != nil {
		t.Fatal(err)
	}
	tokens := 0
	s.identity = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		tokens++
		if r.URL.Host != "169.254.169.254" || r.Header.Get("Metadata") != "true" || r.URL.Query().Get("resource") != "https://storage.azure.com/" {
			t.Fatal("incorrect identity request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"access_token":"synthetic","expires_in":"3600"}`))}, nil
	})}
	methods := []string{}
	s.client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		methods = append(methods, r.Method)
		if r.URL.String() != "https://photos.blob.core.windows.net/profiles/avatar.png" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Fatal("incorrect publication request")
		}
		status := 202
		if r.Method == "PUT" {
			body, _ := io.ReadAll(r.Body)
			if string(body) != "image-bytes" || r.ContentLength != 11 || r.Header.Get("x-ms-blob-type") != "BlockBlob" || r.Header.Get("x-ms-blob-cache-control") != "no-store" {
				t.Fatal("incorrect image upload")
			}
			status = 201
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	file := filepath.Join(t.TempDir(), "photo")
	_ = os.WriteFile(file, []byte("image-bytes"), 0600)
	if err = s.Put(context.Background(), "avatar.png", file); err != nil {
		t.Fatal(err)
	}
	if err = s.Delete(context.Background(), "avatar.png"); err != nil {
		t.Fatal(err)
	}
	if tokens != 1 || strings.Join(methods, ",") != "PUT,DELETE" {
		t.Fatal(tokens, methods)
	}
	if s.Delete(context.Background(), "default-v1.png") == nil || s.Delete(context.Background(), "../other.png") == nil {
		t.Fatal("shared default or container escape accepted")
	}
}
func TestRejectUnsafeStorageEndpoints(t *testing.T) {
	for _, v := range []string{"http://photos.blob.core.windows.net/profiles", "https://example.com/profiles", "https://user:secret@photos.blob.core.windows.net/profiles", "https://photos.blob.core.windows.net/profiles?sig=secret", "https://photos.blob.core.windows.net/"} {
		if _, err := New(v); err == nil {
			t.Fatal(v)
		}
	}
}
func TestStorageFailuresAreNotSuccess(t *testing.T) {
	s, _ := New("https://photos.blob.core.windows.net/profiles")
	s.identity = &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"access_token":"synthetic","expires_in":"3600"}`))}, nil
	})}
	status := 503
	s.client = &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("private-error-body"))}, nil
	})}
	err := s.Delete(context.Background(), "avatar.png")
	if err == nil || strings.Contains(err.Error(), "private-error-body") {
		t.Fatal(err)
	}
	status = 404
	if err = s.Delete(context.Background(), "avatar.png"); err != nil {
		t.Fatal(err)
	}
}
