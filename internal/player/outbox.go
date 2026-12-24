// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"errors"
	"time"
)

var errOutboxConflict = errors.New("outbox conflict")

// Older encrypted documents can contain unexpired PV leases. Never reissue a
// lease. Wait for the previous consumer's deadline before broker publication.
type outboxState struct {
	Status     string    `json:"status"`
	Attempts   int       `json:"attempts,omitempty"`
	Next       time.Time `json:"next_attempt_at,omitempty"`
	LeaseUntil time.Time `json:"lease_until,omitempty"`
}

func (o outboxState) ready(now time.Time) bool {
	return !now.Before(o.Next) && (o.Status == "pending" || o.Status == "leased" && !now.Before(o.LeaseUntil))
}
