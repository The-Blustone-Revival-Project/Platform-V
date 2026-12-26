// SPDX-License-Identifier: GPL-3.0-only
package region

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const schema = `CREATE TABLE IF NOT EXISTS account_region(
 pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,
 country TEXT NOT NULL DEFAULT '', changed INTEGER NOT NULL CHECK(changed IN (0,1)),
 mode TEXT NOT NULL CHECK(mode IN ('automatic','manual')),
 offset_minutes INTEGER CHECK(offset_minutes BETWEEN -720 AND 840),
 change_at INTEGER NOT NULL, after_minutes INTEGER NOT NULL CHECK(after_minutes BETWEEN -720 AND 840),
 pending_minutes INTEGER CHECK(pending_minutes BETWEEN -720 AND 840),
 pending_change_at INTEGER NOT NULL, pending_after_minutes INTEGER NOT NULL CHECK(pending_after_minutes BETWEEN -720 AND 840),
 effective INTEGER NOT NULL, revision INTEGER NOT NULL, started INTEGER NOT NULL CHECK(started IN (0,1)),
 CHECK((effective=0)=(pending_minutes IS NULL))
)`

// Upgrade the earlier named-zone schema as one transaction. Preserve the
// profile flag, remaining change, current day and any pending choice.
func EnsureSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var named bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('account_region') WHERE name='zone')").Scan(&named); err != nil {
		return err
	}
	if named {
		if _, err = tx.Exec("ALTER TABLE account_region RENAME TO old_account_region"); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	if named {
		if err = convertProfiles(tx, time.Now()); err != nil {
			return err
		}
		if _, err = tx.Exec("DROP TABLE old_account_region"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func convertProfiles(tx *sql.Tx, now time.Time) error {
	rows, err := tx.Query("SELECT pvid,country,changed,mode,zone,pending,effective,revision,started FROM old_account_region")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint32
		var p Profile
		var active, pending string
		if err = rows.Scan(&id, &p.Country, &p.Changed, &p.Mode, &active, &pending, &p.Effective, &p.Revision, &p.Started); err != nil {
			return err
		}
		if pending != "" && p.Effective <= now.Unix() {
			active, pending, p.Effective = pending, "", 0
		}
		if active != "" {
			p.Active, err = convertZone(active, now, p.Mode == "manual" && pending == "")
			if err != nil {
				return err
			}
		}
		if pending != "" {
			p.Pending, err = convertZone(pending, time.Unix(p.Effective, 0), p.Mode == "manual")
			if err != nil {
				return err
			}
		}
		p.Revision++
		if err = p.Save(context.Background(), tx, id); err != nil {
			return err
		}
	}
	return rows.Err()
}

func convertZone(name string, at time.Time, manual bool) (Schedule, error) {
	loc := location(name)
	if loc == nil {
		return Schedule{}, errors.New("cannot migrate unknown supply time zone")
	}
	s := automatic(loc, at)
	if !s.Offset.Valid {
		return Schedule{}, errors.New("cannot migrate invalid supply offset")
	}
	if manual {
		return fixed(s.Offset.V), nil
	}
	return s, nil
}
