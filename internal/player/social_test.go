// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/region"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"testing"
)

func TestGlobalFriendsWorldContextAndPermanentLike(t *testing.T) {
	s := fixture(t)
	ctx := accounts.WithServerSelection(t.Context(), 4)
	a, e := s.Accounts.Register(region.WithLogin(ctx, &region.Login{Country: "CA"}), "_SR")
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Accounts.Register(ctx, "_SR")
	if e != nil {
		t.Fatal(e)
	}
	x, y := a.Account.PVID, b.Account.PVID
	if _, e = s.ResolvePlayerContext(ctx, x, a.OTP, 1, "", false); !errors.Is(e, accounts.ErrCredentials) {
		t.Fatal("wrong context", e)
	}
	f := url.Values{"target_pvid": {fmt.Sprint(y)}}
	for range 2 {
		v, err := s.relate(ctx, x, a.OTP, "ToggleLike", f)
		if err != nil || v.(socialRow)["cnt"] != int64(1) {
			t.Fatal(v, err)
		}
	}
	v, e := s.relate(ctx, x, a.OTP, "FriendRequest", f)
	if e != nil {
		t.Fatal(e)
	}
	retry, e := s.relate(ctx, x, a.OTP, "FriendRequest", f)
	if e != nil || retry.(socialRow)["friend_id"] != v.(socialRow)["friend_id"] {
		t.Fatal(retry, e)
	}
	accept := url.Values{"target_friend_id": {fmt.Sprint(v.(socialRow)["friend_id"])}}
	if _, e = s.relate(ctx, x, a.OTP, "FriendReqAccept", accept); e == nil {
		t.Fatal("accepted own request")
	}
	if _, e = s.relate(ctx, y, b.OTP, "FriendReqAccept", accept); e != nil {
		t.Fatal(e)
	}
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO account_vip(pvid,vip_exp) VALUES(?,99)", x)
		return err
	}); e != nil {
		t.Fatal(e)
	}
	c, e := s.ResolvePlayerContext(ctx, x, a.OTP, 4, "", false)
	if e != nil || c.WorldContext["vip_exp"] != uint32(99) {
		t.Fatal(c, e)
	}
	if _, ok := c.WorldContext["friend_vip"].(map[uint32]uint32)[y]; !ok {
		t.Fatal("missing world friend", c)
	}
	if e = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var flag string
		if err := tx.QueryRow("SELECT country FROM account_region WHERE pvid=?", x).Scan(&flag); err != nil || flag != "CA" {
			t.Fatal("missing region", err)
		}
		if _, err := tx.Exec("DELETE FROM accounts WHERE pvid=?", x); err != nil {
			return err
		}
		if err := tx.QueryRow("SELECT country FROM account_region WHERE pvid=?", x).Scan(&flag); err != sql.ErrNoRows {
			t.Fatal("regional settings survived erasure", err)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	v, e = s.relate(ctx, y, b.OTP, "GetLikeCnt", f)
	if e != nil || v.(socialRow)["cnt"] != int64(1) {
		t.Fatal("lost likes", v, e)
	}
	c, e = s.ResolvePlayerContext(ctx, y, b.OTP, 4, "", false)
	if e != nil || len(c.WorldContext["friend_vip"].(map[uint32]uint32)) != 0 {
		t.Fatal(c, e)
	}
}
