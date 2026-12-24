// SPDX-License-Identifier: GPL-3.0-only
package storage

import (
	"context"
	"database/sql"
	"strconv"
)

// Account-bound preference rows share the account transaction and encryption
// key. The foreign key removes them on guest or linked-account erasure.
func (s *SQLite) ReadGamePreferencesTx(ctx context.Context, tx *sql.Tx, id uint32) ([]byte, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT value FROM game_notification_preferences WHERE pvid=?", id).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.open(raw, []byte("game-preferences:"+strconv.FormatUint(uint64(id), 10)))
}
func (s *SQLite) WriteGamePreferencesTx(ctx context.Context, tx *sql.Tx, id uint32, raw []byte) error {
	blob, err := s.seal(raw, []byte("game-preferences:"+strconv.FormatUint(uint64(id), 10)))
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO game_notification_preferences VALUES(?,?) ON CONFLICT(pvid) DO UPDATE SET value=excluded.value", id, blob)
	return err
}
