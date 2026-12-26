// SPDX-License-Identifier: GPL-3.0-only
package accounts

import "context"

type exclusiveKey struct{}
type applicationKey struct{}
type familyKey struct{}

func PlatformExclusive(ctx context.Context) bool { v, _ := ctx.Value(exclusiveKey{}).(bool); return v }

// WithApp is for requests whose title has already passed the configured allowlist.
func WithApp(ctx context.Context, app string) context.Context {
	return context.WithValue(ctx, applicationKey{}, app)
}
func SelectedApp(ctx context.Context) string { v, _ := ctx.Value(applicationKey{}).(string); return v }

// WithFamily carries the private adapter's authenticated login context only
// until the repository binds the new session in the login transaction.
func WithFamily(ctx context.Context, family [32]byte) context.Context {
	return context.WithValue(ctx, familyKey{}, family)
}
func Family(ctx context.Context) ([32]byte, bool) {
	f, ok := ctx.Value(familyKey{}).([32]byte)
	return f, ok
}
func (s Service) WorldApp(id int32) string {
	if app := s.GameApps[id]; app != "" {
		return app
	}
	return s.DefaultApp
}
func (s Service) AllowsApp(app string) bool {
	if app == "" {
		return false
	}
	if app == s.DefaultApp {
		return true
	}
	for _, a := range s.GameApps {
		if a == app {
			return true
		}
	}
	return false
}
func (s Service) lookup(ctx context.Context, app string, id uint32) (Record, error) {
	// Unconfigured repository users keep the original registration-app check.
	if s.DefaultApp != "" {
		if !s.AllowsApp(app) {
			return Record{}, ErrCredentials
		}
		ctx = WithApp(ctx, app)
	}
	return s.Repo.Lookup(ctx, id)
}
