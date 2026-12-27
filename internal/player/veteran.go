// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/registry"
	"database/sql"
	"errors"
	"net/http"
)

// The stock daily sign-in receipt always advertises 20 points. Only PV
// determines the amount and the UTC day. The caller echoes the day to
// prevent a delayed retry crossing midnight from claiming tomorrow's XP.
const dailyVeteranXP = 20

type veteranReceipt struct {
	Previous uint32 `json:"prev"`
	Current  uint32 `json:"cur"`
}

func (h Validator) dailyVeteran(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		PVID uint32 `json:"pvid"`
		OTP  string `json:"otp"`
		Day  string `json:"utc_day"`
	}
	if !registry.ValidJSON(body) || decode(body, &req) != nil || req.PVID == 0 || req.OTP == "" || len(req.OTP) > 255 || len(req.Day) != 10 {
		send(w, 400, map[string]bool{"valid": false})
		return
	}
	world := h.boundWorld(r)
	if world <= 0 {
		send(w, 403, map[string]bool{"valid": false})
		return
	}
	ctx := r.Context()
	s := h.Service
	var result veteranReceipt
	stale := errors.New("day changed")
	err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		now := s.now()
		if req.Day != now.Format("2006-01-02") {
			return stale
		}
		if _, err := s.Store.ValidateGameTx(ctx, tx, s.gameApp(world), req.PVID, world, req.OTP, "", now); err != nil {
			return err
		}
		var err error
		result, err = creditDailyVeteran(tx, req.PVID, req.Day)
		return err
	})
	switch {
	case errors.Is(err, stale):
		send(w, 409, map[string]bool{"valid": false})
	case errors.Is(err, accounts.ErrCredentials) || errors.Is(err, accounts.ErrFrozen):
		send(w, 401, map[string]bool{"valid": false})
	case err != nil:
		send(w, 503, map[string]bool{"valid": false})
	default:
		send(w, 200, result)
	}
}

// The conditional write serializes claims even when two different worlds
// race. A repeated claim returns the current balance with zero delta.
func creditDailyVeteran(tx *sql.Tx, id uint32, day string) (veteranReceipt, error) {
	var out veteranReceipt
	res, err := tx.Exec(`INSERT INTO veteran_daily(pvid,utc_day) VALUES(?,?)
 ON CONFLICT(pvid) DO UPDATE SET utc_day=excluded.utc_day
 WHERE veteran_daily.utc_day < excluded.utc_day`, id, day)
	if err != nil {
		return out, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return out, err
	}
	if n == 1 {
		_, err = tx.Exec(`INSERT INTO account_vip(pvid,vip_exp) VALUES(?,?)
 ON CONFLICT(pvid) DO UPDATE SET vip_exp=vip_exp+excluded.vip_exp`, id, dailyVeteranXP)
		if err != nil {
			return out, err
		}
	}
	err = tx.QueryRow("SELECT vip_exp FROM account_vip WHERE pvid=?", id).Scan(&out.Current)
	if err == nil {
		out.Previous = out.Current - uint32(n)*dailyVeteranXP
	}
	return out, err
}
