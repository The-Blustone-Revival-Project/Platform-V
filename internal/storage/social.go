// SPDX-License-Identifier: GPL-3.0-only
package storage

import "blustone-platformv/internal/region"

// Both account references are indexed so deleting either participant only
// visits their rows. The account delete transaction also covers these cascades.
// No world ID participates in the identity of a friendship or VIP balance.
func (s *SQLite) ensureSocialSchema() error {
	if err := region.EnsureSchema(s.db); err != nil {
		return err
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS friendships(
   low_pvid INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
   high_pvid INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
   established_at INTEGER NOT NULL,
   PRIMARY KEY(low_pvid,high_pvid), CHECK(low_pvid<high_pvid))`,
		`CREATE INDEX IF NOT EXISTS friendships_high ON friendships(high_pvid,low_pvid)`,
		`CREATE TABLE IF NOT EXISTS social_edges(
   source_pvid INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
   target_pvid INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
   kind TEXT NOT NULL CHECK(kind IN ('request','block','like','recommendation','invitation')),
   created_at INTEGER NOT NULL,
   PRIMARY KEY(source_pvid,kind,target_pvid), CHECK(source_pvid<>target_pvid))`,
		// Refresh the blocker's authorization without disclosing the blocked ID to Queue.
		`CREATE TRIGGER IF NOT EXISTS chat_block AFTER INSERT ON social_edges WHEN new.kind='block' BEGIN
 INSERT OR IGNORE INTO chat_revocations SELECT grant_id,unixepoch() FROM chat_language WHERE pvid=new.source_pvid;
 UPDATE chat_language SET grant_id=lower(hex(randomblob(32))) WHERE pvid=new.source_pvid;END`,
		`CREATE INDEX IF NOT EXISTS social_edges_target ON social_edges(target_pvid,kind,source_pvid)`,
		// NULL sender denotes system mail. Deleting a player removes the entire
		// message, including its copy in the other participant's view.
		`CREATE TABLE IF NOT EXISTS player_mail(
   id INTEGER PRIMARY KEY AUTOINCREMENT,
   sender_pvid INTEGER REFERENCES accounts(pvid) ON DELETE CASCADE,
   recipient_pvid INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
   sent_at INTEGER NOT NULL, body_cipher BLOB NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS mail_age ON player_mail(sent_at)`,
		`CREATE INDEX IF NOT EXISTS player_mail_sender ON player_mail(sender_pvid)`,
		`CREATE INDEX IF NOT EXISTS player_mail_recipient ON player_mail(recipient_pvid,sent_at)`,
		// Keep the original account foreign keys. A legacy row without a
		// delivery record has unknown scope and is never shown to players.
		`CREATE TABLE IF NOT EXISTS mail_delivery(
          id INTEGER PRIMARY KEY REFERENCES player_mail(id) ON DELETE CASCADE,
          world INTEGER NOT NULL CHECK(world>=0), expires INTEGER NOT NULL,
          event TEXT UNIQUE, grant_id TEXT UNIQUE, state TEXT NOT NULL,
          opened INTEGER NOT NULL DEFAULT 0, archived INTEGER NOT NULL DEFAULT 0,
          hide_sender INTEGER NOT NULL DEFAULT 0, hide_recipient INTEGER NOT NULL DEFAULT 0)`,
		`CREATE INDEX IF NOT EXISTS mail_grant_states ON mail_delivery(state,id) WHERE state IN ('available','pending')`,
		`CREATE INDEX IF NOT EXISTS mail_expiry ON mail_delivery(expires) WHERE expires>0`,
		// One encrypted job per owner send. Login events capture only matching
		// visits, including logins between worker ticks.
		`CREATE TABLE IF NOT EXISTS world_mail_jobs(
 id TEXT PRIMARY KEY, proof TEXT NOT NULL, world INTEGER NOT NULL,
 sender INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
 recipient INTEGER REFERENCES accounts(pvid) ON DELETE CASCADE,
 starts INTEGER NOT NULL, ends INTEGER NOT NULL, cursor INTEGER NOT NULL DEFAULT 0,
 due INTEGER NOT NULL, body BLOB)`,
		`CREATE INDEX IF NOT EXISTS world_mail_due ON world_mail_jobs(due) WHERE body IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS world_mail_login ON world_mail_jobs(world,ends) WHERE ends>0 AND body IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS world_mail_sender ON world_mail_jobs(sender)`,
		`CREATE INDEX IF NOT EXISTS world_mail_target ON world_mail_jobs(recipient)`,
		`CREATE TABLE IF NOT EXISTS world_mail_logins(
 job TEXT REFERENCES world_mail_jobs(id) ON DELETE CASCADE,
 pvid INTEGER REFERENCES accounts(pvid) ON DELETE CASCADE, delivered INTEGER NOT NULL DEFAULT 0, PRIMARY KEY(job,pvid))`,
		`CREATE INDEX IF NOT EXISTS world_mail_visitor ON world_mail_logins(pvid)`,
		`CREATE INDEX IF NOT EXISTS visits_by_server ON account_visits(server_id,pvid)`,
		`CREATE TABLE IF NOT EXISTS social_ids(
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 low INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
 high INTEGER NOT NULL REFERENCES accounts(pvid) ON DELETE CASCADE,
 UNIQUE(low,high),CHECK(low<high))`,
		`CREATE INDEX IF NOT EXISTS social_ids_high ON social_ids(high)`,
		`CREATE TABLE IF NOT EXISTS social_totals(pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,
 likes INTEGER NOT NULL DEFAULT 0 CHECK(likes BETWEEN 0 AND 4294967295))`,
		// Keep the historical column name. Each source stores its latest local reward day across worlds and resets.
		`CREATE TABLE IF NOT EXISTS veteran_goals(
   pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,
   utc_day TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS veteran_daily(
   pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,
   utc_day TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS account_vip(
   pvid INTEGER PRIMARY KEY REFERENCES accounts(pvid) ON DELETE CASCADE,
   vip_exp INTEGER NOT NULL DEFAULT 0 CHECK(typeof(vip_exp)='integer' AND vip_exp>=0))`,
	} {
		if _, err := s.db.Exec(statement); err != nil {
			return err
		}
	}
	// Earlier local mail jobs relied on the inbox letter as their receipt.
	// Preserve active event deliveries before the first retention sweep.
	var present bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('world_mail_logins') WHERE name='delivered')").Scan(&present); err != nil {
		return err
	}
	if !present {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec("ALTER TABLE world_mail_logins ADD COLUMN delivered INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT OR IGNORE INTO world_mail_logins(job,pvid,delivered)
 SELECT j.id,m.recipient_pvid,1 FROM mail_delivery d JOIN player_mail m ON m.id=d.id
 JOIN world_mail_jobs j ON j.id=substr(d.event,1,instr(d.event,':')-1)
 WHERE j.ends>0 AND j.body IS NOT NULL AND d.event=j.id||':'||m.recipient_pvid`); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	_, err := s.db.Exec("CREATE INDEX IF NOT EXISTS world_mail_pending ON world_mail_logins(job,pvid) WHERE delivered=0")
	return err
}

// Bind ciphertext to the message and destination so swapping rows fails closed.
func (s *SQLite) SealMail(body []byte, aad string) ([]byte, error) {
	return s.seal(body, []byte("mail:"+aad))
}
func (s *SQLite) OpenMail(body []byte, aad string) ([]byte, error) {
	return s.open(body, []byte("mail:"+aad))
}
