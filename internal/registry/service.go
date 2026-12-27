// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"time"
)

// Service applies registry permissions and revisions, then projects records into
// the native client catalog. Record IDs remain stable when disabled or erased;
// display order, language preference and recommendation are independent policy.
type Service struct {
	ApprovedChat   map[int32]ChatURLs
	AuditRetention time.Duration
	Repo           Repository
	Probes         *ProbePolicy
	Now            func() time.Time
	OwnerAvailable func(context.Context, string) (bool, error)
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func pv(st *State, actor string) error {
	if st.Roles[actor] != PVOwner {
		return fail(403, "forbidden", "PV Owner permission is required")
	}
	return nil
}
func owned(st *State, actor string, id int32) (Server, error) {
	v, ok := st.Servers[id]
	if !ok {
		return v, fail(404, "server_not_found", "Server does not exist")
	}
	if v.Erased {
		return Server{}, fail(410, "server_erased", "The numeric server reservation has been anonymized")
	}
	if st.Roles[actor] != PVOwner && (st.Roles[actor] != ServerOwner || v.Owner != actor) {
		return Server{}, fail(403, "forbidden", "This server belongs to another owner")
	}
	return v, nil
}
func active(st State, id int32) bool { v, ok := st.Servers[id]; return ok && !v.Disabled }
func reserveVersion(st *State, v Server) error {
	key := strconv.FormatUint(v.ResourceVersion, 10)
	if location, ok := st.VersionLocations[key]; ok && location != v.ResourceDownloadURL {
		return fail(409, "resource_version_conflict", "Resource version is already reserved for a different download location")
	}
	st.VersionLocations[key] = v.ResourceDownloadURL
	return nil
}
func protectPreference(st State, id int32, languages []string) error {
	for lang, pref := range st.Settings.Preferred {
		if pref == id && !slices.Contains(languages, lang) {
			return fail(409, "preferred_server_in_use", "PV Owner must change the language preference first")
		}
	}
	return nil
}
func cleanOrder(st *State) {
	for lang, ids := range st.Settings.ServerOrder {
		st.Settings.ServerOrder[lang] = slices.DeleteFunc(ids, func(id int32) bool {
			v, ok := st.Servers[id]
			return !ok || v.Disabled || !slices.Contains(v.Languages, lang)
		})
	}
}
func resetHealth(h Health) Health {
	return Health{Status: "unknown", Generation: h.Generation + 1, Incident: h.Incident}
}

func (s *Service) Create(ctx context.Context, c Command, f Fields) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if len(f.ChatURLs) > 0 {
			if err := pv(st, c.Actor); err != nil {
				return nil, err
			}
		}
		if err := f.validate(s.Probes); err != nil {
			return nil, err
		}
		if st.NextID > math.MaxInt32 {
			return nil, fail(409, "server_ids_exhausted", "Server ID space is exhausted")
		}
		v := Server{ID: int32(st.NextID), Owner: c.Actor, Fields: f, CreatedAt: c.Now, UpdatedAt: c.Now, Health: resetHealth(Health{})}
		if err := reserveVersion(st, v); err != nil {
			return nil, err
		}
		st.NextID++
		v.ContactHistory = []ContactRecord{{v.Owner, c.Now}}
		st.Servers[v.ID] = v
		return agreementView(*st, v, c.Now), nil
	})
}
func (s *Service) Update(ctx context.Context, c Command, id int32, p Patch) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		if len(p.ChatURLs) > 0 {
			if st.Roles[c.Actor] != PVOwner {
				approved := s.ApprovedChat[id]
				for key, value := range p.ChatURLs {
					if approved[key] == "" || value != nil && *value != approved[key] {
						return nil, fail(403, "chat_destination_unapproved", "PV must approve the endpoint for this world and channel")
					}
				}
			}
			for key := range p.ChatURLs {
				if !slices.Contains(ChatKeys(), key) {
					return nil, fail(422, "invalid_chat_url", "Unknown chat key")
				}
			}
		}
		oldURL := v.HealthCheckURL
		for key := range p.WebLinks {
			if !slices.Contains(WebLinkKeys(), key) {
				return nil, fail(422, "invalid_web_link", "Unknown world web-link key")
			}
		}
		p.apply(&v.Fields)
		if e = v.Fields.validate(s.Probes); e != nil {
			return nil, e
		}
		if e = protectPreference(*st, id, v.Languages); e != nil {
			return nil, e
		}
		if e = reserveVersion(st, v); e != nil {
			return nil, e
		}
		if oldURL != v.HealthCheckURL {
			v.Health = resetHealth(v.Health)
		}
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		cleanOrder(st)
		return agreementView(*st, v, c.Now), nil
	})
}
func (s *Service) disable(ctx context.Context, c Command, id int32) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		if st.Settings.Fallback != nil && *st.Settings.Fallback == id {
			return nil, fail(409, "preferred_server_in_use", "PV Owner must change the fallback first")
		}
		for _, pref := range st.Settings.Preferred {
			if pref == id {
				return nil, fail(409, "preferred_server_in_use", "PV Owner must change language preferences first")
			}
		}
		v.Disabled = true
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		cleanOrder(st)
		return map[string]any{"id": id, "disabled": true}, nil
	})
}
func (s *Service) Transfer(ctx context.Context, c Command, id int32, owner string) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if e := pv(st, c.Actor); e != nil {
			return nil, e
		}
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		if !ValidDiscordID(owner) || (st.Roles[owner] != ServerOwner && st.Roles[owner] != PVOwner) {
			return nil, fail(422, "invalid_owner", "Recipient must have a Server Owner or PV Owner role")
		}
		if v.Owner != owner {
			// Capabilities belong to the world. Acceptance belongs to its owner.
			v.AgreementAcceptance = nil
			v.SupportsPlatformManda = false
		}
		v.Owner = owner
		v.ContactHistory = append(v.ContactHistory, ContactRecord{v.Owner, c.Now})
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		return agreementView(*st, v, c.Now), nil
	})
}
func (s *Service) Role(ctx context.Context, c Command, id, role string) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if e := pv(st, c.Actor); e != nil {
			return nil, e
		}
		if !ValidDiscordID(id) || !slices.Contains([]string{PVOwner, ServerOwner, "none"}, role) {
			return nil, fail(422, "invalid_role", "Use a valid Discord ID and pv_owner, server_owner or none")
		}
		if st.Roles[id] == PVOwner && role != PVOwner {
			count := 0
			for _, r := range st.Roles {
				if r == PVOwner {
					count++
				}
			}
			if count <= 1 {
				return nil, fail(409, "last_pv_owner", "The last PV Owner cannot be demoted")
			}
		}
		if role == "none" {
			delete(st.Roles, id)
		} else {
			st.Roles[id] = role
		}
		return map[string]string{"discord_user_id": id, "role": role}, nil
	})
}
func (s *Service) Configure(ctx context.Context, c Command, settings Settings) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if e := pv(st, c.Actor); e != nil {
			return nil, e
		}
		if e := validateSettings(*st, settings); e != nil {
			return nil, e
		}
		if st.Settings.Health != settings.Health {
			for id, v := range st.Servers {
				v.Health = resetHealth(v.Health)
				st.Servers[id] = v
			}
		}
		st.Settings = settings
		return settings, nil
	})
}

// The start timestamp is the complete manual-maintenance state. Past means
// immediate, future means scheduled, and there is no automatic end.
func (s *Service) Maintenance(ctx context.Context, c Command, id int32, startsAt *time.Time) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		v.MaintenanceStartsAt = nil
		if startsAt != nil {
			at := startsAt.UTC()
			v.MaintenanceStartsAt = &at
		}
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		return agreementView(*st, v, c.Now), nil
	})
}
func (s *Service) Crowded(ctx context.Context, c Command, id int32, enabled bool) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if e := pv(st, c.Actor); e != nil {
			return nil, e
		}
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		v.Crowded = enabled
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		return agreementView(*st, v, c.Now), nil
	})
}

func (s *Service) SupportsPlatformManda(ctx context.Context, c Command, id int32, enabled bool) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if e := pv(st, c.Actor); e != nil {
			return nil, e
		}
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		v.SupportsPlatformManda = enabled
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		return agreementView(*st, v, c.Now), nil
	})
}

type NewGrant struct {
	Enabled bool       `json:"enabled"`
	Mode    string     `json:"expiration_mode"`
	At      *time.Time `json:"expires_at"`
}

func (s *Service) GrantNew(ctx context.Context, c Command, id int32, grant NewGrant) (Reply, error) {
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if e := pv(st, c.Actor); e != nil {
			return nil, e
		}
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		var expiry *time.Time
		if grant.Enabled {
			switch grant.Mode {
			case "", "none":
				if grant.At != nil {
					return nil, fail(422, "invalid_expiry", "Use expiration_mode=at for a timestamp")
				}
			case "default":
				if grant.At != nil {
					return nil, fail(422, "invalid_expiry", "Do not combine default with a timestamp")
				}
				if st.Settings.DefaultNewTTL != nil {
					v := c.Now.Add(time.Duration(*st.Settings.DefaultNewTTL) * time.Second)
					expiry = &v
				}
			case "at":
				if grant.At == nil || !grant.At.After(c.Now) {
					return nil, fail(422, "invalid_expiry", "Expiry must be in the future")
				}
				v := grant.At.UTC()
				expiry = &v
			default:
				return nil, fail(422, "invalid_expiry", "Use none, default or at")
			}
		}
		v.New = grant.Enabled
		v.NewExpiresAt = expiry
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		return agreementView(*st, v, c.Now), nil
	})
}

type CatalogRow struct {
	SupportsReset bool  `json:"supports_reset,omitempty"`
	ID            int32 `json:"srv_id"`
	State         int   `json:"state"`
}
type CatalogName struct {
	ID          int32  `json:"srv_id"`
	Lang        string `json:"lang"`
	Name        string `json:"name"`
	Description string `json:"desc"`
}
type Option struct {
	Key   string `json:"key"`
	Value int32  `json:"val"`
}
type Catalog struct {
	Rows        []CatalogRow  `json:"app_srv_list"`
	Names       []CatalogName `json:"app_srv_name_list"`
	Options     []Option      `json:"client_option"`
	Recommended *int32        `json:"recommended_server_id"`
}

func project(st State, lang string, now time.Time) (Catalog, error) {
	result := Catalog{Rows: []CatalogRow{}, Names: []CatalogName{}, Options: []Option{}}
	ids := []int32{}
	languages := map[string]bool{}
	for id, v := range st.Servers {
		if !v.Disabled {
			ids = append(ids, id)
			for _, l := range v.Languages {
				languages[l] = true
			}
		}
	}
	slices.Sort(ids)
	if len(ids) == 0 {
		return result, nil
	}
	groups := []string{}
	if Language(lang) {
		groups = append(groups, lang)
	}
	for _, l := range st.Settings.LanguageOrder {
		if !slices.Contains(groups, l) {
			groups = append(groups, l)
		}
	}
	remaining := []string{}
	for l := range languages {
		if !slices.Contains(groups, l) {
			remaining = append(remaining, l)
		}
	}
	sort.Strings(remaining)
	groups = append(groups, remaining...)
	seen := map[int32]bool{}
	for _, l := range groups {
		ordered := append(append([]int32{}, st.Settings.ServerOrder[l]...), ids...)
		for _, id := range ordered {
			v, ok := st.Servers[id]
			if !ok || v.Disabled || seen[id] || !slices.Contains(v.Languages, l) {
				continue
			}
			seen[id] = true
			result.Rows = append(result.Rows, CatalogRow{v.SupportsReset, id, agreementClientState(st, v, now)})
			// Localize to the requesting client. If unavailable, provide a name in
			// its language slot using this world's first declared localization.
			nameLang := lang
			if !Language(nameLang) {
				nameLang = "en"
			}
			text, ok := v.Localizations[nameLang]
			if !ok {
				text = v.Localizations[v.Languages[0]]
			}
			result.Names = append(result.Names, CatalogName{id, nameLang, text.Name, text.Description})
		}
	}
	candidates := []int32{}
	for _, id := range ids {
		if slices.Contains(st.Servers[id].Languages, lang) {
			candidates = append(candidates, id)
		}
	}
	var preferred int32
	if len(candidates) == 1 {
		preferred = candidates[0]
	} else if id, ok := st.Settings.Preferred[lang]; ok && active(st, id) {
		preferred = id
	} else if st.Settings.Fallback != nil && active(st, *st.Settings.Fallback) {
		preferred = *st.Settings.Fallback
	}
	if preferred == 0 {
		return result, fail(409, "preference_required", "PV Owner must configure a preferred or fallback server before publishing this catalog")
	}
	result.Recommended = &preferred
	result.Options = append(result.Options, Option{"recommend_server", preferred})
	return result, nil
}
func (s *Service) Catalog(ctx context.Context, lang string) (Catalog, uint64, error) {
	st, e := s.Repo.Read(ctx)
	if e != nil {
		return Catalog{}, 0, e
	}
	if s.OwnerAvailable != nil {
		for id, v := range st.Servers {
			if v.Disabled || v.Owner == "" {
				continue
			}
			allowed, err := s.OwnerAvailable(ctx, v.Owner)
			if err != nil {
				return Catalog{}, 0, err
			}
			if !allowed {
				v.Disabled = true
				st.Servers[id] = v
			}
		}
	}
	c, e := project(st, lang, s.now())
	return c, st.Revision, e
}
func (s *Service) Resolve(ctx context.Context, id int32) (Server, bool, error) {
	st, e := s.Repo.Read(ctx)
	if e != nil {
		return Server{}, false, e
	}
	v, ok := st.Servers[id]
	if ok && !v.Disabled && s.OwnerAvailable != nil {
		allowed, err := s.OwnerAvailable(ctx, v.Owner)
		if err != nil {
			return Server{}, false, err
		}
		if !allowed {
			return v, false, nil
		}
	}
	return v, ok && !v.Disabled && agreementClientState(st, v, s.now()) != 5, nil
}

// HealthResult is only accepted for the exact configuration that was probed.
func (s *Service) HealthResult(ctx context.Context, id int32, generation uint64, good bool, now time.Time) error {
	return s.Repo.System(ctx, func(st *State) error {
		v, ok := st.Servers[id]
		if !ok || v.Disabled || v.Health.Generation != generation {
			return nil
		}
		v.Health.CheckedAt = &now
		if good {
			v.Health.Failures = 0
			v.Health.Successes++
			if v.Health.Successes >= st.Settings.Health.RecoveryThreshold {
				v.Health.Successes = st.Settings.Health.RecoveryThreshold
				v.Health.Status = "healthy"
			}
		} else {
			v.Health.Successes = 0
			v.Health.Failures++
			if v.Health.Failures >= st.Settings.Health.FailureThreshold {
				v.Health.Failures = st.Settings.Health.FailureThreshold
				if v.Health.Status != "unhealthy" {
					v.Health.Incident++
				}
				v.Health.Status = "unhealthy"
			}
		}
		st.Servers[id] = v
		return nil
	})
}

func target(id int32) string { return fmt.Sprintf("%d", id) }

// SetDisabled preserves identity/history and is reversible. Re-enabling resets
// health to unknown so an old successful probe cannot immediately admit players.
func (s *Service) SetDisabled(ctx context.Context, c Command, id int32, disabled bool) (Reply, error) {
	if disabled {
		return s.disable(ctx, c, id)
	}
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		v, e := owned(st, c.Actor, id)
		if e != nil {
			return nil, e
		}
		v.Disabled = false
		v.Health = resetHealth(v.Health)
		v.UpdatedAt = c.Now
		st.Servers[id] = v
		return agreementView(*st, v, c.Now), nil
	})
}
