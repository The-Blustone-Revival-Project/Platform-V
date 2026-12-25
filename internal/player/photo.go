// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/avatar"
	"context"
	"database/sql"
	"errors"
	"image"
	"strconv"

	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

var avatarPattern = regexp.MustCompile(`^(a_)?[a-f0-9]{32}$`)
var photoPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}\.png$`)

// Build 28010 attaches a portrait to RE_PHOTO only at exactly 100 by 100.
// A valid PNG at any other size can download successfully and still be blank.
const portraitSize = 100

// Only Discord's global-avatar CDN path can be fetched. Caller-supplied URLs,
// redirects and credentials are not accepted. Static PNG avoids animated-image
// dependencies in the old native image loader and strips source metadata.
func (s *Service) RefreshPhoto(ctx context.Context, actor, hash string, client *http.Client) error {
	if !validActor(actor) || (hash != "" && !avatarPattern.MatchString(hash)) {
		return errors.New("invalid_avatar")
	}
	identity, e := s.Linked(ctx, actor)
	if e != nil {
		return e
	}
	if hash != "" && identity.AvatarHash == hash && photoPattern.MatchString(identity.Photo) {
		if info, err := os.Stat(filepath.Join(s.PhotoDir, identity.Photo)); err == nil && info.Mode().IsRegular() {
			return nil
		}
	}
	remote := "https://cdn.discordapp.com/avatars/" + actor + "/" + hash + ".png?size=256"
	if hash == "" {
		id, _ := strconv.ParseUint(actor, 10, 64)
		index := (id >> 22) % 6
		if identity.DiscordDiscriminator != "" && identity.DiscordDiscriminator != "0" {
			d, err := strconv.ParseUint(identity.DiscordDiscriminator, 10, 16)
			if err != nil || d > 9999 {
				return errors.New("invalid_avatar")
			}
			index = d % 5
		}
		remote = "https://cdn.discordapp.com/embed/avatars/" + strconv.FormatUint(index, 10) + ".png"
	}
	if client == nil {
		return errors.New("avatar_unavailable")
	}
	req, e := http.NewRequestWithContext(ctx, "GET", remote, nil)
	if e != nil {
		return e
	}
	r, e := client.Do(req)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return errors.New("avatar_unavailable")
	}
	f, e := os.CreateTemp(s.PhotoDir, "incoming-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = io.Copy(f, io.LimitReader(r.Body, (4<<20)+1)); e != nil {
		f.Close()
		return e
	}
	info, e := f.Stat()
	if e != nil || info.Size() > 4<<20 {
		f.Close()
		return errors.New("avatar_too_large")
	}
	if _, e = f.Seek(0, 0); e != nil {
		f.Close()
		return e
	}
	cfg, _, e := image.DecodeConfig(f)
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
		f.Close()
		return errors.New("invalid_avatar_image")
	}
	_, _ = f.Seek(0, 0)
	img, _, e := image.Decode(f)
	f.Close()
	if e != nil {
		return e
	}
	return s.publishPortrait(ctx, actor, hash, identity, img)
}

// Keep normalization and publication together so local and blob-backed
// deployments serve the same pixels under the newly allocated URL.
func (s *Service) publishPortrait(ctx context.Context, actor, hash string, identity Identity, img image.Image) error {
	normalized := image.NewRGBA(image.Rect(0, 0, portraitSize, portraitSize))
	draw.CatmullRom.Scale(normalized, normalized.Bounds(), img, img.Bounds(), draw.Src, nil)
	name, e := token()
	if e != nil {
		return e
	}
	name += ".png"
	dest := filepath.Join(s.PhotoDir, name)
	out, e := os.OpenFile(dest+".incoming", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	e = png.Encode(out, normalized)
	if e == nil {
		e = out.Sync()
	}
	closeErr := out.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		os.Remove(dest + ".incoming")
		return e
	}
	// Publish before committing the new URL; an upload failure preserves the
	// previous avatar. The local copy remains available to exports and backups.
	if s.PhotoPublisher != nil {
		if e = s.PhotoPublisher.Put(ctx, name, dest+".incoming"); e != nil {
			os.Remove(dest + ".incoming")
			return e
		}
	}
	e = s.change(ctx, func(st *State, _ *sql.Tx) error {
		v, ok := st.Links[actor]
		if !ok || v.PVID != identity.PVID || v.PhotoRevision != identity.PhotoRevision {
			return errors.New("photo_changed_retry")
		}
		if e := os.Rename(dest+".incoming", dest); e != nil {
			return e
		}
		v.Photo = name
		v.PhotoRevision++
		v.AvatarHash = hash
		st.Links[actor] = v
		return nil
	})
	if e != nil {
		if s.PhotoPublisher != nil {
			if cleanupErr := s.PhotoPublisher.Delete(ctx, name); cleanupErr != nil {
				// Keep an unreferenced local marker so hourly cleanup can retry the
				// blob deletion after an outage or a failed account transaction.
				if _, statErr := os.Stat(dest); os.IsNotExist(statErr) {
					_ = os.Rename(dest+".incoming", dest)
				}
				return e
			}
		}
		os.Remove(dest)
		os.Remove(dest + ".incoming")
	}
	return e
}
func (s *Service) ServePhoto(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == avatar.Path {
		avatar.Serve(w, r)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.WriteHeader(405)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/profiles/")
	if !photoPattern.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	active := false
	e := s.change(r.Context(), func(st *State, _ *sql.Tx) error {
		for _, v := range st.Links {
			if v.Photo == name {
				active = true
				break
			}
		}
		return nil
	})
	if e != nil {
		http.Error(w, "Unavailable", 503)
		return
	}
	if !active {
		http.NotFound(w, r)
		return
	}
	if info, err := os.Stat(filepath.Join(s.PhotoDir, name)); err != nil || !info.Mode().IsRegular() {
		// An unavailable copied photo still renders an image; refresh can repair it.
		avatar.Serve(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public,max-age=3600")
	http.ServeFile(w, r, filepath.Join(s.PhotoDir, name))
}

// Files no longer referenced are collected hourly; active files are never
// removed by age alone. External blobs are deleted first so a storage outage
// leaves a local marker for retry. The shared default is outside this directory.
func (s *Service) CleanPhotos(ctx context.Context) error {
	return s.change(ctx, func(st *State, _ *sql.Tx) error {
		active := map[string]bool{}
		for _, v := range st.Links {
			active[v.Photo] = true
		}
		entries, e := os.ReadDir(s.PhotoDir)
		if e != nil {
			return e
		}
		for _, f := range entries {
			if !f.IsDir() && (strings.HasPrefix(f.Name(), "incoming-") || strings.HasSuffix(f.Name(), ".incoming")) {
				info, err := f.Info()
				if err != nil {
					return err
				}
				if s.now().Sub(info.ModTime()) > time.Hour {
					if err = os.Remove(filepath.Join(s.PhotoDir, f.Name())); err != nil {
						return err
					}
				}
				continue
			}
			if f.IsDir() || !photoPattern.MatchString(f.Name()) || active[f.Name()] {
				continue
			}
			if s.PhotoPublisher != nil {
				if e = s.PhotoPublisher.Delete(ctx, f.Name()); e != nil {
					return e
				}
			}
			if e = os.Remove(filepath.Join(s.PhotoDir, f.Name())); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
		return nil
	})
}

// profileURL is the shared projection used by native, browser and private APIs.
func (s *Service) profileURL(v Identity) string {
	origin := s.ProfileOrigin
	if origin == "" {
		origin = s.PublicURL
	}
	if v.Photo != "" {
		return origin + "/profiles/" + v.Photo
	}
	return origin + avatar.Path
}
