// SPDX-License-Identifier: GPL-3.0-only
// Package blobphotos publishes normalized avatars using the VM managed identity.
// Local files remain available for account exports and encrypted backups.
package blobphotos

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type Store struct {
	base             string
	client, identity *http.Client
	mu               sync.Mutex
	token            string
	expires          time.Time
}

func New(container string) (*Store, error) {
	u, err := url.Parse(container)
	if err != nil || u.Scheme != "https" || !strings.HasSuffix(u.Hostname(), ".blob.core.windows.net") || u.Port() != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(strings.Split(strings.Trim(u.Path, "/"), "/")) != 1 || strings.Trim(u.Path, "/") == "" {
		return nil, errors.New("invalid profile blob container")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // IMDS is link-local; never send it through a proxy.
	refuse := func(*http.Request, []*http.Request) error { return errors.New("redirect refused") }
	return &Store{base: strings.TrimSuffix(u.String(), "/"), client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: refuse}, identity: &http.Client{Timeout: 5 * time.Second, Transport: transport, CheckRedirect: refuse}}, nil
}

func (s *Store) accessToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && time.Now().Add(time.Minute).Before(s.expires) {
		return s.token, nil
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://169.254.169.254/metadata/identity/oauth2/token?api-version=2018-02-01&resource=https%3A%2F%2Fstorage.azure.com%2F", nil)
	req.Header.Set("Metadata", "true")
	r, err := s.identity.Do(req)
	if err != nil {
		return "", errors.New("profile identity unavailable")
	}
	defer r.Body.Close()
	var token struct {
		Access  string `json:"access_token"`
		Expires int    `json:"expires_in,string"`
	}
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&token) != nil || token.Access == "" || token.Expires <= 0 {
		return "", errors.New("profile identity unavailable")
	}
	s.token, s.expires = token.Access, time.Now().Add(time.Duration(token.Expires)*time.Second)
	return s.token, nil
}

func (s *Store) request(ctx context.Context, method, name string, body io.Reader, size int64) error {
	// PV creates random names. Protect the shared default and container boundary.
	if strings.ContainsAny(name, "/\\?#") || !strings.HasSuffix(name, ".png") || name == "default-v1.png" {
		return errors.New("invalid profile object")
	}
	token, err := s.accessToken(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+"/"+url.PathEscape(name), body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("x-ms-version", "2023-11-03")
	req.Header.Set("x-ms-date", time.Now().UTC().Format(http.TimeFormat))
	if method == "PUT" {
		req.ContentLength = size
		req.Header.Set("x-ms-blob-type", "BlockBlob")
		req.Header.Set("Content-Type", "image/png")
		req.Header.Set("x-ms-blob-cache-control", "no-store")
	} else {
		req.Header.Set("x-ms-delete-snapshots", "include")
	}
	r, err := s.client.Do(req)
	if err != nil {
		return errors.New("profile storage unavailable")
	}
	defer r.Body.Close()
	if method == "PUT" && r.StatusCode == 201 || method == "DELETE" && (r.StatusCode == 202 || r.StatusCode == 404) {
		return nil
	}
	return errors.New("profile storage rejected operation")
}

func (s *Store) Put(ctx context.Context, name, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return s.request(ctx, "PUT", name, f, info.Size())
}

func (s *Store) Delete(ctx context.Context, name string) error {
	return s.request(ctx, "DELETE", name, nil, 0)
}
