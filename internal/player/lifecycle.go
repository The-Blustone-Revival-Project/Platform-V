// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// RunWorkers maintains PV-owned lifecycle work and the separate Natara notification
// queue and private service-message tasks. Nothing is emailed.
func (s *Service) RunWorkers(ctx context.Context, log *slog.Logger, concurrency int) {
	if err := s.CleanServiceMessages(ctx); err != nil {
		log.Error("service_message_cleanup_failed")
	}
	// Each periodic task has a single producer. A slow run coalesces missed
	// ticks instead of starting another copy or growing an unbounded backlog.
	slots := make(chan struct{}, concurrency)
	var group sync.WaitGroup
	every := func(period time.Duration, run func()) {
		group.Go(func() {
			ticker := time.NewTicker(period)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
				select {
				case <-ctx.Done():
					return
				case slots <- struct{}{}:
				}
				if ctx.Err() == nil {
					run()
				}
				<-slots
			}
		})
	}
	every(15*time.Second, func() {
		if err := s.NotificationsTick(ctx); err != nil {
			log.Error("notification_scheduler_failed")
		}
	})
	every(time.Minute, func() {
		if err := s.CompleteDeletions(ctx); err != nil {
			log.Error("player_deletion_pending")
		}
	})
	every(time.Hour, func() {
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
	})
	group.Wait()
}
