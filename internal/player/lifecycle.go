// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"log/slog"
	"time"
)

// Run maintains PV-owned lifecycle work and the separate Natara notification
// queue and private service-message tasks. Nothing is emailed.
func (s *Service) Run(ctx context.Context, log *slog.Logger) {
	if err := s.CleanServiceMessages(ctx); err != nil {
		log.Error("service_message_cleanup_failed")
	}
	notifications := time.NewTicker(15 * time.Second)
	defer notifications.Stop()
	deletions := time.NewTicker(time.Minute)
	defer deletions.Stop()
	cleanup := time.NewTicker(time.Hour)
	defer cleanup.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-notifications.C:
			if err := s.NotificationsTick(ctx); err != nil {
				log.Error("notification_scheduler_failed")
			}
		case <-deletions.C:
			if err := s.CompleteDeletions(ctx); err != nil {
				log.Error("player_deletion_pending")
			}
		case <-cleanup.C:
			started := time.Now()
			if err := s.CleanServiceMessages(ctx); err != nil {
				log.Error("service_message_cleanup_failed")
			}
			if pending, blocked, oldest, err := s.QueueSummary(ctx); err != nil {
				log.Error("service_message_summary_failed")
			} else {
				log.Info("service_message_summary", "pending", pending, "blocked", blocked, "oldest_pending_seconds", int64(oldest.Seconds()))
			}
			ok := true
			if err := s.Cleanup(ctx); err != nil {
				ok = false
				log.Error("player_cleanup_failed")
			}
			if err := s.CleanPhotos(ctx); err != nil {
				ok = false
				log.Error("photo_cleanup_failed")
			}
			outcome := "success"
			if !ok {
				outcome = "failure"
			}
			log.Info("player_housekeeping", "outcome", outcome, "duration_ms", time.Since(started).Milliseconds())
		}
	}
}
