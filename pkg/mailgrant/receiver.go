// SPDX-License-Identifier: GPL-3.0-only
// Package mailgrant implements the world side of PV reward delivery for
// SQLite-backed worlds. Mount only on a private listener requiring mTLS.
package mailgrant

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

type Item struct {
	Code     string `json:"code"`
	Quantity uint32 `json:"quantity"`
}

type Grant struct {
	ID    string `json:"grant_id"`
	World int32  `json:"world_id"`
	PVID  uint32 `json:"pvid"`
	Items []Item `json:"item_list"`
}

// Install once in the inventory database. Include receipts in the same
// backup/restore boundary as inventory. Do not expire them on a retry timer.
func Install(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS pv_mail_grants(
 grant_id TEXT PRIMARY KEY, pvid INTEGER NOT NULL, digest BLOB NOT NULL)`)
	return err
}

type Receiver struct {
	DB         *sql.DB
	World      int32
	PVIdentity string
	// Credit must reject unknown/deleted players and invalid items. Apply all
	// mutations through tx only, never in a separate database or remote call.
	Credit func(context.Context, *sql.Tx, uint32, []Item) error
}

var grantKey = regexp.MustCompile("^[0-9a-f]{48}$")
var itemKey = regexp.MustCompile("^[a-zA-Z0-9_.:-]{1,100}$")

func (h Receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 || len(r.TLS.PeerCertificates[0].URIs) != 1 || !strings.HasPrefix(h.PVIdentity, "spiffe://") || r.TLS.PeerCertificates[0].URIs[0].String() != h.PVIdentity {
		w.WriteHeader(403)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Method != "POST" || media != "application/json" || err != nil || r.URL.RawQuery != "" {
		w.WriteHeader(400)
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	var g Grant
	if dec.Decode(&g) != nil || dec.Decode(new(any)) != io.EOF || g.World != h.World || g.World <= 0 || g.PVID == 0 || !grantKey.MatchString(g.ID) || len(g.Items) == 0 || len(g.Items) > 32 {
		w.WriteHeader(400)
		return
	}
	for _, item := range g.Items {
		if !itemKey.MatchString(item.Code) || item.Quantity == 0 {
			w.WriteHeader(400)
			return
		}
	}
	if h.DB == nil || h.Credit == nil || h.apply(r.Context(), g) != nil {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"grant_id": g.ID, "applied": true})
}

func (h Receiver) apply(ctx context.Context, g Grant) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(raw)
	tx, err := h.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "INSERT INTO pv_mail_grants VALUES(?,?,?) ON CONFLICT(grant_id) DO NOTHING", g.ID, g.PVID, digest[:])
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var prior []byte
		if err := tx.QueryRowContext(ctx, "SELECT digest FROM pv_mail_grants WHERE grant_id=?", g.ID).Scan(&prior); err != nil {
			return err
		}
		if !slices.Equal(prior, digest[:]) {
			return errors.New("grant conflict")
		}
	} else if err := h.Credit(ctx, tx, g.PVID, g.Items); err != nil {
		return err
	}
	return tx.Commit()
}
