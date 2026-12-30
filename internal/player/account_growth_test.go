// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/observability"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAccountGrowthCountsOnlyCommittedTransitions(t *testing.T) {
	s := fixture(t)
	guest, err := s.Accounts.Register(context.Background(), "_SR")
	if err != nil {
		t.Fatal(err)
	}
	link := Attempt{LinkPVID: guest.Account.PVID}
	for _, tc := range []struct {
		name, discord   string
		attempt         Attempt
		wantErr         bool
		created, linked int
	}{
		{"Discord signup", "10001", Attempt{}, false, 1, 1},
		{"returning user", "10001", Attempt{}, false, 0, 0},
		{"stale guest link", "10002", Attempt{LinkPVID: guest.Account.PVID, LinkEpoch: -1}, true, 0, 0},
		{"guest upgrade", "10002", link, false, 0, 1},
		{"same binding before sign-in", "10002", link, false, 0, 0},
		{"conflict", "10003", link, true, 0, 0},
		{"return after upgrade", "10002", Attempt{}, false, 0, 0},
		{"stale proof after sign-in", "10002", link, true, 0, 0},
		{"fresh proof of same link", "10002", Attempt{LinkPVID: guest.Account.PVID, LinkEpoch: 1}, false, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			log, err := observability.Logger(&logs, "info")
			if err != nil {
				t.Fatal(err)
			}
			handler := observability.New(log).Wrap("web", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, err := s.Complete(r.Context(), tc.attempt, DiscordUser{ID: tc.discord})
				if (err != nil) != tc.wantErr {
					t.Fatalf("unexpected link result %v", err)
				}
			}))
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/oauth/discord/callback", nil))
			var event map[string]any
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]int{"account_created": tc.created, "discord_linked": tc.linked} {
				got, present := event[key]
				if present != (want != 0) || (present && got != float64(want)) {
					t.Errorf("%s = %v, expected count %d", key, got, want)
				}
			}
		})
	}
}
