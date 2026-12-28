// SPDX-License-Identifier: GPL-3.0-only
package mailbox

import (
	"context"
	"database/sql"
	"time"
)

func (s *Service) retentionSeconds() int64 {
	days := 7
	if s != nil && s.RetentionDays > 0 {
		days = s.RetentionDays
	}
	return int64(days) * 86400
}

// Sent and received share a single row. A shorter publisher deadline wins.
// Never discard a legacy grant whose inventory commit is still uncertain.
func (s *Service) Prune(ctx context.Context, now time.Time) error {
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM player_mail WHERE id IN (
 SELECT m.id FROM player_mail m LEFT JOIN mail_delivery d ON d.id=m.id
 WHERE m.sent_at<=? AND coalesce(d.state,'none')<>'pending'
 ORDER BY m.sent_at LIMIT 256)`, now.Unix()-s.retentionSeconds())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM player_mail WHERE id IN (
 SELECT id FROM mail_delivery WHERE expires>0 AND expires<=? AND state<>'pending'
 ORDER BY expires LIMIT 256)`, now.Unix())
		return err
	})
	if err != nil || len(s.Worlds) == 0 {
		return err
	}
	// Retry outstanding claims after unrelated letters are pruned. The next
	// sweep removes the rows once the world acknowledges their original keys.
	_, err = s.recoverGrants(ctx, 8, true)
	return err
}
