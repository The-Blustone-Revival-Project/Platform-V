// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"context"
	"database/sql"
	"time"
)

// Activity retains a tally and a high-water day, never a daily event log.
// A backwards clock cannot count the same recent date again. Historical days
// for upgraded accounts are intentionally not inferred from server visits.
type Activity struct {
	TrackingSince *time.Time `json:"tracking_since"`
	Days          int64      `json:"days_adventuring"`
	LastLogin     *time.Time `json:"last_login_at"`
	PreviousLogin *time.Time `json:"previous_login_at"`
}

func recordActivity(ctx context.Context, tx *sql.Tx, id uint32, at time.Time) error {
	at = at.UTC()
	_, err := tx.ExecContext(ctx, `INSERT INTO account_activity(pvid,tracking_since,days,last_day,last_login) VALUES(?,?,1,?,?)
	ON CONFLICT(pvid) DO UPDATE SET
	days=days+CASE WHEN excluded.last_day>last_day THEN 1 ELSE 0 END,
	last_day=MAX(last_day,excluded.last_day),
	previous_login=CASE WHEN excluded.last_login>last_login THEN last_login ELSE previous_login END,
	last_login=MAX(last_login,excluded.last_login)`, id, at.Unix(), at.Format("2006-01-02"), at.Unix())
	return err
}

func ReadActivityTx(ctx context.Context, tx *sql.Tx, id uint32) (Activity, error) {
	var result Activity
	var since, last int64
	var previous sql.NullInt64
	err := tx.QueryRowContext(ctx, "SELECT tracking_since,days,last_login,previous_login FROM account_activity WHERE pvid=?", id).Scan(&since, &result.Days, &last, &previous)
	if err == sql.ErrNoRows {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	a, b := time.Unix(since, 0).UTC(), time.Unix(last, 0).UTC()
	result.TrackingSince, result.LastLogin = &a, &b
	if previous.Valid {
		p := time.Unix(previous.Int64, 0).UTC()
		result.PreviousLogin = &p
	}
	return result, nil
}
