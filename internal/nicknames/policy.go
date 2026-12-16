// SPDX-License-Identifier: GPL-3.0-only
// Package nicknames separates mandatory identity rules from overridable moderation.
package nicknames

import (
	"embed"
	"encoding/json"
	"errors"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed badwords.json reserved.json
var data embed.FS

var (
	ErrInvalid   = errors.New("invalid_nickname")
	ErrLength    = errors.New("nickname_length")
	ErrBlocked   = errors.New("nickname_blocked")
	ErrReserved  = errors.New("nickname_reserved")
	ErrTaken     = errors.New("nickname_taken")
	ErrConfirmed = errors.New("nickname_already_confirmed")
)

type Policy struct {
	bad      []string
	reserved map[string]bool
}

// Key preserves canonical Unicode equivalence without equating lookalike scripts.
func Key(s string) string {
	return norm.NFC.String(cases.Fold().String(norm.NFC.String(strings.TrimSpace(s))))
}

func New(bad, reserved []string) *Policy {
	p := &Policy{reserved: map[string]bool{}}
	seen := map[string]bool{}
	for _, s := range bad {
		k := Key(s)
		if k != "" && !seen[k] {
			seen[k] = true
			p.bad = append(p.bad, k)
		}
	}
	for _, s := range reserved {
		if k := Key(s); k != "" {
			p.reserved[k] = true
		}
	}
	return p
}

func Default(extra []string) *Policy {
	var bad, reserved []string
	b, _ := data.ReadFile("badwords.json")
	if json.Unmarshal(b, &bad) != nil {
		panic("invalid bundled nickname data")
	}
	b, _ = data.ReadFile("reserved.json")
	if json.Unmarshal(b, &reserved) != nil {
		panic("invalid bundled reserved names")
	}
	return New(bad, append(reserved, extra...))
}

// Check never lets a trusted moderator bypass reservations or native-format bounds.
// The 64-codepoint bound retains the existing service display-name limit.
func (p *Policy) Check(name string, approved bool) (string, error) {
	if !utf8.ValidString(name) {
		return "", ErrInvalid
	}
	name = strings.TrimSpace(name)
	if len(name) == 0 || utf8.RuneCountInString(name) > 64 || len(name) > 254 {
		return "", ErrLength
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return "", ErrInvalid
		}
	}
	key := Key(name)
	if p.reserved[key] {
		return "", ErrReserved
	}
	if !approved {
		for _, word := range p.bad {
			if strings.Contains(key, word) {
				return "", ErrBlocked
			}
		}
	}
	return name, nil
}
