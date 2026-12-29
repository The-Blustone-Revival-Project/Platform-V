// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/storage"
	"context"
	"database/sql"
	"sort"
	"time"
)

type WorldVisit struct {
	ServerID int32     `json:"server_id"`
	FirstAt  time.Time `json:"first_at"`
	LastAt   time.Time `json:"last_at"`
}

// Statistics describes PV registration/logins, not gameplay time or a claim
// that a game-world login completed. The timeline uses existing visit rows.
type Statistics struct {
	Likes             int64         `json:"like_count"`
	Records           []worldRecord `json:"records,omitempty"`
	JoinedAt          time.Time     `json:"joined_at"`
	AccountAgeDays    int64         `json:"account_age_days"`
	DiscordLinkedAt   *time.Time    `json:"discord_linked_at"`
	DiscordLinkedDays *int64        `json:"discord_linked_days"`
	storage.Activity
	SecondsSincePreviousLogin *int64       `json:"seconds_since_previous_login"`
	WorldsVisited             int          `json:"worlds_visited"`
	WorldTimeline             []WorldVisit `json:"world_timeline"`
	WorldHistorySinceCreation bool         `json:"world_history_since_creation"`
}

// Keep per-hunter pulls in the owner export only, outside profile responses.
func (s *Statistics) omitPullHistory() {
	for i := range s.Records {
		s.Records[i].Snapshot.Lifetime.HunterPulls = nil
		s.Records[i].Snapshot.Run.HunterPulls = nil
	}
}

func (s *Service) Statistics(ctx context.Context, id uint32) (Statistics, error) {
	var result Statistics
	err := s.change(ctx, func(st *State, tx *sql.Tx) error {
		var err error
		result, err = s.statisticsTx(ctx, tx, st, id)
		return err
	})
	return result, err
}

func (s *Service) statisticsTx(ctx context.Context, tx *sql.Tx, st *State, id uint32) (Statistics, error) {
	result := Statistics{WorldTimeline: []WorldVisit{}}
	var created int64
	if err := tx.QueryRowContext(ctx, "SELECT a.created_at,coalesce(t.likes,0) FROM accounts a LEFT JOIN social_totals t ON t.pvid=a.pvid WHERE a.pvid=?", id).Scan(&created, &result.Likes); err != nil {
		return result, err
	}
	now := s.now()
	result.JoinedAt = time.Unix(created, 0).UTC()
	result.AccountAgeDays = elapsedDays(now, result.JoinedAt)
	for _, v := range st.Links {
		if v.PVID == id {
			at := v.LinkedAt
			days := elapsedDays(now, at)
			result.DiscordLinkedAt = &at
			result.DiscordLinkedDays = &days
			break
		}
	}
	var err error
	result.Activity, err = storage.ReadActivityTx(ctx, tx, id)
	if err != nil {
		return result, err
	}
	if result.PreviousLogin != nil {
		seconds := int64(now.Sub(*result.PreviousLogin) / time.Second)
		if seconds < 0 {
			seconds = 0
		}
		result.SecondsSincePreviousLogin = &seconds
	}
	history, err := visits(ctx, tx, id)
	if err != nil {
		return result, err
	}
	for _, v := range history {
		result.WorldTimeline = append(result.WorldTimeline, WorldVisit{v.ServerID, v.FirstAt, v.LastAt})
	}
	sort.Slice(result.WorldTimeline, func(i, j int) bool {
		a, b := result.WorldTimeline[i], result.WorldTimeline[j]
		if a.FirstAt.Equal(b.FirstAt) {
			return a.ServerID < b.ServerID
		}
		return a.FirstAt.Before(b.FirstAt)
	})
	if result.Records, err = s.records(ctx, tx, id); err != nil {
		return result, err
	}
	result.WorldsVisited = len(result.WorldTimeline)
	var coverage int64
	err = tx.QueryRowContext(ctx, "SELECT since FROM account_coverage WHERE pvid=?", id).Scan(&coverage)
	if err != nil && err != sql.ErrNoRows {
		return result, err
	}
	result.WorldHistorySinceCreation = err == nil && coverage <= created
	return result, nil
}

func elapsedDays(now, at time.Time) int64 {
	if now.Before(at) {
		return 0
	}
	return int64(now.Sub(at) / (24 * time.Hour))
}
