// SPDX-License-Identifier: GPL-3.0-only

// Package region keeps the public profile flag independent of the private
// schedule. A PVID owns both settings, including before a Discord link exists.
package region

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	_ "time/tzdata" // the production image is built FROM scratch

	"golang.org/x/text/language"
)

// Stock FL_XX sprites with standard country/territory codes. FL_NONE and
// the nonstandard VS entry are not selectable.
const codes = " AD AE AF AG AI AL AM AO AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MI MK MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW "

func Codes() []string            { return strings.Fields(codes) }
func Supported(code string) bool { return len(code) == 2 && strings.Contains(codes, " "+code+" ") }

// Android uses Locale.toString (e.g. zh_TW_#Hant). Raw avoids a likely
// territory inferred from a language-only tag. Forget the rest of extra_data.
func Country(extra string) string {
	var data struct {
		Locale string `json:"locale"`
	}
	if json.Unmarshal([]byte(extra), &data) != nil || len(data.Locale) > 80 {
		return ""
	}
	raw, _, _ := strings.Cut(data.Locale, "_#")
	tag, err := language.Parse(strings.ReplaceAll(raw, "_", "-"))
	if err != nil {
		return ""
	}
	_, _, r := tag.Raw()
	if code := r.String(); Supported(code) {
		return code
	}
	return ""
}

type Profile struct {
	Country         string
	Changed         bool
	Mode            string
	Active, Pending Schedule
	Effective       int64
	Revision        int64
	Started         bool
}

func Load(ctx context.Context, tx *sql.Tx, id uint32, now time.Time) (Profile, error) {
	p := Profile{Mode: "automatic"}
	err := tx.QueryRowContext(ctx, `SELECT country,changed,mode,offset_minutes,change_at,after_minutes,
 pending_minutes,pending_change_at,pending_after_minutes,effective,revision,started
 FROM account_region WHERE pvid=?`, id).Scan(&p.Country, &p.Changed, &p.Mode,
		&p.Active.Offset, &p.Active.ChangeAt, &p.Active.After,
		&p.Pending.Offset, &p.Pending.ChangeAt, &p.Pending.After,
		&p.Effective, &p.Revision, &p.Started)
	if errors.Is(err, sql.ErrNoRows) {
		// An upgraded player may already have receipts on the UTC schedule.
		// New registrations call us before their first visit is recorded.
		err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM account_visits WHERE pvid=?)", id).Scan(&p.Started)
	}

	p.advance(now)
	return p, err
}

func (p Profile) Save(ctx context.Context, tx *sql.Tx, id uint32) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO account_region(
 pvid,country,changed,mode,offset_minutes,change_at,after_minutes,
 pending_minutes,pending_change_at,pending_after_minutes,effective,revision,started)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(pvid) DO UPDATE SET country=excluded.country,changed=excluded.changed,mode=excluded.mode,
 offset_minutes=excluded.offset_minutes,change_at=excluded.change_at,after_minutes=excluded.after_minutes,
 pending_minutes=excluded.pending_minutes,pending_change_at=excluded.pending_change_at,
 pending_after_minutes=excluded.pending_after_minutes,effective=excluded.effective,
 revision=excluded.revision,started=excluded.started`,
		id, p.Country, p.Changed, p.Mode, p.Active.Offset, p.Active.ChangeAt, p.Active.After,
		p.Pending.Offset, p.Pending.ChangeAt, p.Pending.After, p.Effective, p.Revision, p.Started)
	return err
}

func location(name string) *time.Location {
	if name == "UTC" {
		return time.UTC
	}
	if len(name) > 80 || !strings.Contains(name, "/") || strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "right/") || strings.HasPrefix(name, "posix/") {
		return nil
	}
	for _, ch := range name {
		if !(ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || ch >= '0' && ch <= '9' || strings.ContainsRune("/_+-", ch)) {
			return nil
		}
	}

	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return loc
}

// The native HTTP handler passes only a seed country and a lazy lookup.
// The SQLite login transaction fills in the committed flag for its reply.
type Login struct {
	Country  string
	Estimate func() string
}
type loginKey struct{}

func WithLogin(ctx context.Context, l *Login) context.Context {
	return context.WithValue(ctx, loginKey{}, l)
}

func ApplyLogin(ctx context.Context, tx *sql.Tx, id uint32, now time.Time) error {
	l, _ := ctx.Value(loginKey{}).(*Login)
	if l == nil {
		return nil
	}
	p, err := Load(ctx, tx, id, now)
	if err != nil {
		return err
	}
	old := p
	if p.Country == "" && Supported(l.Country) {
		p.Country = l.Country
	}
	if p.Mode == "automatic" && l.Estimate != nil {
		p.Estimate(l.Estimate(), now)
	}
	p.Started = true
	l.Country = p.Country
	if old == p {
		return nil
	}
	return p.Save(ctx, tx, id)
}
