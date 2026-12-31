// SPDX-License-Identifier: GPL-3.0-only
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Ownership erasure is distinct from Disabled. An erased row is a permanent
// numeric tombstone, not a restorable server configuration. Audit logs are not
// edited here: their retention policy is independent of operational row data.
func (s *Service) EraseOwner(ctx context.Context, actor string) error {
	return s.Repo.EraseOwner(ctx, actor, s.now())
}
func (s *Service) CanEraseOwner(ctx context.Context, actor string) error {
	st, e := s.Repo.Read(ctx)
	if e != nil {
		return e
	}
	return canEraseOwner(st, actor)
}
func canEraseOwner(st State, actor string) error {
	if st.Roles[actor] != PVOwner {
		return nil
	}
	count := 0
	for _, role := range st.Roles {
		if role == PVOwner {
			count++
		}
	}
	if count < 2 {
		return fail(409, "last_pv_owner", "Transfer platform ownership before deleting the last PV Owner account")
	}
	return nil
}
func (s *SQLite) EraseOwner(ctx context.Context, actor string, now time.Time) error {
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	st, e := read(tx.QueryRowContext(ctx, "SELECT body FROM registry_state WHERE id=1"))
	if e != nil {
		return e
	}
	if e = canEraseOwner(st, actor); e != nil {
		return e
	}
	if st.VersionLocations == nil {
		st.VersionLocations = map[string]string{}
	}
	erased := map[int32]bool{}
	changed := false
	for id, v := range st.Servers {
		if v.Owner == actor {
			erased[id] = true
			changed = true
			// URLs, localized text and contact history can all carry identifying data.
			// Keep only identity, lifecycle and the non-identifying version reservation.
			st.Servers[id] = Server{ID: id, Fields: Fields{ResourceVersion: v.ResourceVersion}, CreatedAt: v.CreatedAt, UpdatedAt: now, Disabled: true, Erased: true, Health: resetHealth(v.Health)}
		} else {
			history := make([]ContactRecord, 0, len(v.ContactHistory))
			for _, entry := range v.ContactHistory {
				if entry.DiscordID != actor {
					history = append(history, entry)
				} else {
					changed = true
				}
			}
			v.ContactHistory = history
			st.Servers[id] = v
		}
	}
	if _, ok := st.Roles[actor]; ok {
		delete(st.Roles, actor)
		changed = true
	}
	for lang, id := range st.Settings.Preferred {
		if erased[id] {
			delete(st.Settings.Preferred, lang)
		}
	}
	if st.Settings.Fallback != nil && erased[*st.Settings.Fallback] {
		st.Settings.Fallback = nil
	}
	cleanOrder(&st)
	// Retain version numbers permanently without retaining erased owners' URLs.
	// A shared location still in use by another owner's row remains operational.
	for id := range erased {
		v := st.Servers[id]
		shared := false
		for otherID, other := range st.Servers {
			if otherID != id && !other.Erased && other.ResourceVersion == v.ResourceVersion {
				shared = true
				break
			}
		}
		if !shared {
			st.VersionLocations[strconv.FormatUint(v.ResourceVersion, 10)] = ""
		}
	}
	// Cached mutation replies can contain the erased configuration. Remove those
	// replies, but preserve audit log rows and unrelated retry receipts.
	rows, e := tx.QueryContext(ctx, "SELECT actor,key,reply FROM registry_operations")
	if e != nil {
		return e
	}
	type receipt struct{ actor, key string }
	purge := []receipt{}
	for rows.Next() {
		var owner, key string
		var body []byte
		if e = rows.Scan(&owner, &key, &body); e != nil {
			rows.Close()
			return e
		}
		var response struct {
			Data struct {
				Server struct {
					ID int32 `json:"id"`
				} `json:"server"`
				ID int32 `json:"id"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &response)
		if owner == actor || erased[response.Data.ID] || erased[response.Data.Server.ID] || strings.Contains(string(body), `"`+actor+`"`) {
			purge = append(purge, receipt{owner, key})
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, r := range purge {
		if _, e = tx.ExecContext(ctx, "DELETE FROM registry_operations WHERE actor=? AND key=?", r.actor, r.key); e != nil {
			return e
		}
	}
	if changed {
		st.Revision++
		if e = save(ctx, tx, st); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// DisableOwner removes owned worlds from discovery without erasing ownership,
// agreements or configuration. Cancellation deliberately leaves them offline.
func (s *Service) DisableOwner(ctx context.Context, actor string) error {
	if actor == "" {
		return nil
	}
	unchanged := errors.New("no registry ownership")
	err := s.Repo.System(ctx, func(st *State) error {
		now := s.now()
		// Invalidate concurrent creates/transfers even if the owner has
		// no worlds yet, and enables even if they are already disabled.
		changed := st.Roles[actor] != ""
		for id, v := range st.Servers {
			if v.Owner != actor {
				continue
			}
			changed = true
			if !v.Disabled {
				v.Disabled = true
				v.UpdatedAt = now
				v.Health = resetHealth(v.Health)
				st.Servers[id] = v
			}
		}
		if !changed {
			return unchanged
		}
		for lang, id := range st.Settings.Preferred {
			if st.Servers[id].Owner == actor {
				delete(st.Settings.Preferred, lang)
			}
		}
		if id := st.Settings.Fallback; id != nil && st.Servers[*id].Owner == actor {
			st.Settings.Fallback = nil
		}
		cleanOrder(st)
		st.Revision++
		return nil
	})
	if errors.Is(err, unchanged) {
		return nil
	}
	return err
}

// Check the target owner only on administrative writes that can make a
// world available. Never acquire the account store inside a registry write.
// Bind the check to the observed revision so a concurrent disable wins.
func (s *Service) changeForOwner(ctx context.Context, c Command, owner string, enableID int32, change func(*State) (any, error)) (Reply, error) {
	if s.OwnerAvailable == nil {
		return s.Repo.Change(ctx, c, change)
	}
	before, err := s.Repo.Read(ctx)
	if err != nil {
		return Reply{}, err
	}
	if enableID != 0 {
		v, err := owned(&before, c.Actor, enableID)
		if err != nil {
			return Reply{}, err
		}
		owner = v.Owner
	}
	if enableID != 0 || (before.Roles[owner] != "" && (owner == c.Actor || before.Roles[c.Actor] == PVOwner)) {
		ok, err := s.OwnerAvailable(ctx, owner)
		if err != nil {
			return Reply{}, err
		}
		if !ok {
			return Reply{}, fail(409, "account_deletion_pending", "The server owner has a pending deletion")
		}
	}
	return s.Repo.Change(ctx, c, func(st *State) (any, error) {
		if before.Revision != st.Revision {
			return nil, fail(412, "revision_conflict", "Reload the registry revision and review the change")
		}
		return change(st)
	})
}
