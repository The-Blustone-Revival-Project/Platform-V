// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// RunWorkers maintains account state and relays durable outboxes.
// Consumers lease work only from the independent broker.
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
	// Keep the local deadline independent of broker retries and worker slots.
	group.Go(func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.expireExports(ctx) != nil {
					log.Warn("export_finalization_pending")
				}
			}
		}
	})
	if s.Mail != nil {
		every(time.Minute, func() {
			if err := s.Mail.Prune(ctx, s.now()); err != nil && ctx.Err() == nil {
				log.Warn("mail_cleanup_pending")
			}
		})
	}
	if s.Mail != nil && s.Registry != nil {
		every(2*time.Second, func() {
			if err := s.Mail.DeliverBatch(ctx, s.now().Unix(), s.authorizeMail); err != nil && ctx.Err() == nil {
				log.Warn("world_mail_pending")
			}
		})
	}
	// Sweep old outbox entries even if intake or the broker was disabled.
	every(15*time.Second, func() {
		if err := s.relaySupport(ctx); err != nil && ctx.Err() == nil {
			log.Warn("support_email_pending")
		}
	})
	if s.Privacy != nil {
		// One pass at a time bounds memory across worlds. The durable UTC
		// date makes restarts and the frequent catch-up check inexpensive.
		if len(s.RecordWorlds) > 0 {
			every(time.Minute, func() {
				for _, id := range s.RecordWorlds {
					if s.rankWorld(ctx, id) != nil && ctx.Err() == nil {
						log.Warn("world_rankings_pending", "world", id)
					}
				}
			})
		}
		for _, world := range s.RecordWorlds {
			every(5*time.Second, func() {
				if s.collectRecords(ctx, world) != nil && ctx.Err() == nil {
					log.Warn("world_statistics_pending", "world", world)
				}
			})
		}
		every(2*time.Second, func() {
			if s.privacyTick(ctx) != nil && ctx.Err() == nil {
				log.Warn("privacy_queue_work_pending")
			}
		})
	}
	if s.Privacy == nil {
		log.Warn("account_broker_unconfigured_outbox_pending")
		// Standalone PV installations still honor the local erasure deadline.
		// Downstream work remains in the durable outbox until a broker is configured.
		every(time.Minute, func() {
			if err := s.finishLocalDeletions(ctx); err != nil {
				log.Warn("local_deletion_pending")
			}
		})
	}
	if s.Publisher == nil {
		log.Warn("notification_broker_unconfigured")
	}
	if s.BroadcastPublisher != nil {
		every(broadcastInterval, func() {
			if err := s.broadcastTick(ctx); err != nil {
				log.Error("maintenance_broadcast_failed")
			}
		})
	}
	if s.Publisher != nil {
		every(2*time.Second, func() {
			if err := s.publishNotices(ctx); err != nil {
				log.Error("notification_publish_failed")
			}
		})
	}
	every(15*time.Second, func() {
		if err := s.NotificationsTick(ctx); err != nil {
			log.Error("notification_scheduler_failed")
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
