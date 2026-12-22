// SPDX-License-Identifier: GPL-3.0-only
// Package messagequeue supplies shared at-least-once lease mechanics. Persistence,
// audience authorization, payload projection and retention belong to its callers.
package messagequeue

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"
)

var ErrConflict = errors.New("message_lease_conflict")
var ErrExpired = errors.New("message_expired")

type Lease struct {
	Status     string    `json:"status"`
	Attempts   int       `json:"attempts"`
	Next       time.Time `json:"next_attempt_at"`
	Worker     string    `json:"worker,omitempty"`
	LeaseHash  string    `json:"lease_hash,omitempty"`
	LeaseUntil time.Time `json:"lease_until,omitempty"`
}

func Hash(value string) string {
	h := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(h[:])
}
func Token() (string, error) {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func (l Lease) Ready(now time.Time) bool {
	return (l.Status == "pending" || l.Status == "leased") && !now.Before(l.Next) && (l.Status != "leased" || !now.Before(l.LeaseUntil))
}
func (l *Lease) Claim(now time.Time, duration time.Duration, deadline time.Time, worker string) (string, error) {
	if !deadline.IsZero() && !now.Before(deadline) {
		return "", ErrExpired
	}
	if !l.Ready(now) {
		return "", ErrConflict
	}
	token, e := Token()
	if e != nil {
		return "", e
	}
	l.Status = "leased"
	l.Worker = worker
	l.LeaseHash = Hash(token)
	l.Attempts++
	l.LeaseUntil = now.Add(duration)
	if !deadline.IsZero() && deadline.Before(l.LeaseUntil) {
		l.LeaseUntil = deadline
	}
	return token, nil
}
func (l Lease) Matches(worker, token string) bool {
	return l.Worker == worker && l.LeaseHash != "" && l.LeaseHash == Hash(token)
}
func (l *Lease) Renew(now time.Time, duration time.Duration, worker, token string) error {
	if !l.Matches(worker, token) || l.Status != "leased" || !now.Before(l.LeaseUntil) {
		return ErrConflict
	}
	l.LeaseUntil = now.Add(duration)
	return nil
}

// Ack accepts only caller-validated terminal outcomes. A repeated terminal ack
// succeeds with its original token, even after the former lease deadline.
func (l *Lease) Ack(now time.Time, worker, token, outcome string, retry time.Duration, terminal bool) error {
	if !l.Matches(worker, token) {
		return ErrConflict
	}
	if l.Status == outcome && terminal {
		return nil
	}
	if l.Status != "leased" || !now.Before(l.LeaseUntil) {
		return ErrConflict
	}
	if terminal {
		l.Status = outcome
		return nil
	}
	if outcome != "retry" {
		return ErrConflict
	}
	delay := time.Duration(1<<min(l.Attempts, 8)) * time.Second
	// Jitter is bounded and independent of account identity; no sensitive labels.
	var b [1]byte
	if _, e := rand.Read(b[:]); e != nil {
		return e
	}
	delay += time.Duration(b[0]) * time.Millisecond
	if retry > delay {
		delay = retry
	}
	l.Status = "pending"
	l.Next = now.Add(delay)
	l.Worker = ""
	l.LeaseHash = ""
	l.LeaseUntil = time.Time{}
	return nil
}
