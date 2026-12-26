// SPDX-License-Identifier: GPL-3.0-only
package region

import (
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestNamedProfilesUpgrade(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	future := time.Now().Add(time.Hour).Unix()
	for _, q := range []string{
		"PRAGMA foreign_keys=ON",
		"CREATE TABLE accounts(pvid INTEGER PRIMARY KEY)",
		"INSERT INTO accounts VALUES(1),(2),(3),(4)",
		"CREATE TABLE account_region(pvid INTEGER PRIMARY KEY,country TEXT,changed INTEGER,mode TEXT,zone TEXT,pending TEXT,effective INTEGER,revision INTEGER,started INTEGER)",
		"INSERT INTO account_region VALUES(1,'JP',1,'manual','Asia/Kathmandu','',0,3,1),(2,'',0,'automatic','America/New_York','',0,1,1),(3,'GB',0,'manual','Asia/Tokyo','UTC',1,1,1)",
	} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec("INSERT INTO account_region VALUES(4,'',0,'manual','','Asia/Tokyo',?,1,1)", future); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = EnsureSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	read := func(id uint32) Profile {
		t.Helper()
		p, err := Load(t.Context(), tx, id, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := read(1); p.Active != fixed(345) || !p.Changed || p.Country != "JP" || p.Revision != 4 {
		t.Fatal(p)
	}
	if p := read(2); p.Active.ChangeAt <= time.Now().Unix() || p.Mode != "automatic" {
		t.Fatal(p)
	}
	if p := read(3); p.Active != fixed(0) || p.Effective != 0 {
		t.Fatal(p)
	}
	if p := read(4); p.Active.Offset.Valid || p.Pending != fixed(540) || p.Effective != future {
		t.Fatal(p)
	}
	var leftovers int
	if err = tx.QueryRow("SELECT (SELECT count(*) FROM pragma_table_info('account_region') WHERE name IN ('zone','pending'))+(SELECT count(*) FROM sqlite_master WHERE name='old_account_region')").Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatal("old zone storage remains", err)
	}
}
