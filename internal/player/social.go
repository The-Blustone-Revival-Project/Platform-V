// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/accounts"
	"blustone-platformv/internal/nicknames"
	"blustone-platformv/internal/observability"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type socialRow = map[string]any

var errRelation = errors.New("invalid relationship")

func (s *Service) Relations(w http.ResponseWriter, r *http.Request) {
	respond := func(code int, data any) {
		observability.Result(r.Context(), code)
		w.Header().Set("Cache-Control", "no-store")
		send(w, 200, socialRow{"result_code": code, "ret_data": data})
	}
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err != nil || media != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" || r.ParseForm() != nil {
		respond(2, socialRow{})
		return
	}
	f := r.PostForm
	for _, v := range f {
		if len(v) != 1 || strings.ContainsRune(v[0], 0) {
			respond(2, socialRow{})
			return
		}
	}
	// The native catalog request omits app_code. Reject explicitly supplied
	// invalid codes and keep app_code mandatory for all relationship calls.
	catalog := r.URL.Path == "/v2/purchase/ReqIAPRef"
	if f.Get("app_ver") == "" || ((!catalog || f.Has("app_code")) && f.Get("app_code") != s.AccountsApp() && !s.Accounts.AllowsApp(f.Get("app_code"))) {
		respond(2, socialRow{})
		return
	}
	if catalog {
		// No real or simulated billing products in the integrated deployment.
		respond(1, socialRow{"coin_list": []any{}, "bundle_list": []any{}, "item_list": []any{}})
		return
	}
	id := number(f, "pvid")
	otp := f.Get("otp")
	if id == 0 || otp == "" || len(otp) > 255 {
		respond(2, socialRow{})
		return
	}
	data, err := s.relate(accounts.WithApp(r.Context(), f.Get("app_code")), id, otp, strings.TrimPrefix(r.URL.Path, "/relation/"), f)
	switch {
	case err == nil:
		respond(1, data)
	case errors.Is(err, errRelation):
		respond(2001, socialRow{})
	case errors.Is(err, accounts.ErrCredentials) || errors.Is(err, accounts.ErrFrozen):
		respond(3, socialRow{})
	default:
		respond(14, socialRow{})
	}
}
func number(f url.Values, k string) uint32 {
	n, err := strconv.ParseUint(f.Get(k), 10, 32)
	if err != nil {
		return 0
	}
	return uint32(n)
}

type socialTx struct {
	*sql.Tx
	world    int32
	presence presenceSnapshot
	me       uint32
	now      int64
	app      string
	photo    func(uint32) string
}

func (s *Service) social(tx *sql.Tx, st *State, id uint32, app string, world int32, snapshot presenceSnapshot) socialTx {
	photos := map[uint32]string{}
	for _, link := range st.Links {
		photos[link.PVID] = s.profileURL(link)
	}
	return socialTx{tx, world, snapshot, id, s.now().Unix(), app, func(n uint32) string {
		if u := photos[n]; u != "" {
			return u
		}
		return s.profileURL(Identity{})
	}}
}

func (s *Service) relate(ctx context.Context, id uint32, otp, op string, f url.Values) (any, error) {
	if op == "GetSuggestedFriendList" {
		return s.suggested(ctx, id, otp, f)
	}
	var result any
	var cleared bool
	var world int32
	var snapshot presenceSnapshot
	// Read presence outside the write transaction. Recheck the session below
	// so a world change during the network call cannot carry presence across worlds.
	needsPresence := s.Chat != nil && (op == "GetList" || op == "FriendSearch" || op == "GetTargetUserInfo" || op == "GetTargetUserInfoWithAI")
	if op == "RequestRecommend" || needsPresence {
		err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
			if _, err := s.Store.VerifyOTPTx(ctx, tx, s.requestApp(ctx), id, otp, s.now()); err != nil {
				return err
			}
			return tx.QueryRow("SELECT world_id FROM game_sessions WHERE pvid=? AND app_code=?", id, s.requestApp(ctx)).Scan(&world)
		})
		if err != nil {
			return nil, err
		}
	}
	snapshotWorld := world
	if needsPresence {
		snapshot = s.gameChatSnapshot(ctx, world)
	}
	if op == "RequestRecommend" {
		if s.Mail == nil || !s.Mail.HasSummary(world) {
			return nil, errRelation
		}
		v, err := s.Mail.Summary(ctx, world, id)
		if err != nil {
			return nil, err
		}
		cleared = v.Exists && v.Area10
	}
	err := s.change(ctx, func(st *State, tx *sql.Tx) error {
		if _, err := s.Store.VerifyOTPTx(ctx, tx, s.requestApp(ctx), id, otp, s.now()); err != nil {
			return err
		}
		if err := tx.QueryRow("SELECT world_id FROM game_sessions WHERE pvid=? AND app_code=?", id, s.requestApp(ctx)).Scan(&world); err != nil {
			return err
		}
		if world != snapshotWorld {
			snapshot = nil
		}
		m := s.social(tx, st, id, s.requestApp(ctx), world, snapshot)
		var err error
		result, err = m.run(op, f, cleared)
		return err
	})
	return result, err
}

func ids(tx *sql.Tx, q string, args ...any) ([]uint32, error) {
	rows, err := tx.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []uint32{}
	for rows.Next() {
		var n uint32
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

const friendsSQL = `SELECT high_pvid AS id FROM friendships WHERE low_pvid=? UNION ALL SELECT low_pvid FROM friendships WHERE high_pvid=?`
const noBlock = `NOT EXISTS(SELECT 1 FROM social_edges WHERE kind='block' AND ((source_pvid=? AND target_pvid=a.pvid) OR (target_pvid=? AND source_pvid=a.pvid)))`

func (m socialTx) profile(id uint32) (socialRow, error) {
	var name, kind, country string
	var visit int64
	var created, fid, likes, liked, received int64
	err := m.QueryRow(`SELECT coalesce((SELECT last_at FROM account_visits WHERE pvid=a.pvid AND server_id=?),0),a.nickname,a.created_at,coalesce((SELECT country FROM account_region WHERE pvid=a.pvid),''),coalesce(t.likes,0),
 EXISTS(SELECT 1 FROM social_edges WHERE source_pvid=? AND target_pvid=a.pvid AND kind='like'),
 coalesce(i.id,0),CASE WHEN f.low_pvid IS NOT NULL THEN 'friend' WHEN r.source_pvid=? THEN 'request'
 WHEN r.source_pvid IS NOT NULL THEN 'received' ELSE 'candidate' END,coalesce(r.created_at,0)
 FROM accounts a LEFT JOIN social_totals t ON t.pvid=a.pvid
 LEFT JOIN social_ids i ON i.low=min(a.pvid,?) AND i.high=max(a.pvid,?)
 LEFT JOIN friendships f ON f.low_pvid=i.low AND f.high_pvid=i.high
 LEFT JOIN social_edges r ON r.kind='request' AND ((r.source_pvid=i.low AND r.target_pvid=i.high) OR (r.source_pvid=i.high AND r.target_pvid=i.low))
 WHERE a.pvid=? AND EXISTS(SELECT 1 FROM account_games g WHERE g.pvid=a.pvid AND g.app_code=?) AND `+noBlock, m.world, m.me, m.me, m.me, m.me, id, m.app, m.me, m.me).Scan(&visit, &name, &created, &country, &likes, &liked, &fid, &kind, &received)
	if err != nil {
		return nil, err
	}
	// The Friends tab uses tick (Unix milliseconds) to calculate time since last activity.
	lastSeen := m.presence.lastSeen(id, visit)
	return socialRow{"pvid": id, "target_pvid": id, "friend_id": fid, "type": kind, "reg_utc": created, "utc": lastSeen, "tick": lastSeen * 1000, "received_dtm": received,
		"nick_name": name, "nickname": name, "country_code": country, "profile_url": m.photo(id), "profile_status": "", "like_cnt": likes, "is_like": liked}, nil
}
func (m socialTx) run(op string, f url.Values, cleared bool) (any, error) {
	id := number(f, "target_pvid")
	var targets []uint32
	var err error
	start := number(f, "start")
	switch op {
	case "GetLikeCnt", "ToggleLike", "FriendRequest", "SendFriendInviteMsg":
		if id == 0 || id == m.me && op != "GetLikeCnt" {
			return nil, errRelation
		}
		profile, e := m.profile(id)
		if errors.Is(e, sql.ErrNoRows) {
			return nil, errRelation
		}
		if e != nil {
			return nil, e
		}
		switch op {
		case "FriendRequest":
			// A retry after a lost response must return the same pending request.
			if profile["type"] == "request" {
				return socialRow{"friend_id": profile["friend_id"], "target_pvid": id}, nil
			}
			if profile["type"] != "candidate" {
				return nil, errRelation
			}
			r, e := m.Exec("INSERT INTO social_ids(low,high) VALUES(?,?)", min(id, m.me), max(id, m.me))
			if e != nil {
				return nil, e
			}
			fid, e := r.LastInsertId()
			if e != nil {
				return nil, e
			}
			_, e = m.Exec("INSERT INTO social_edges VALUES(?,?,'request',?)", m.me, id, m.now)
			return socialRow{"friend_id": fid, "target_pvid": id}, e
		case "SendFriendInviteMsg":
			if f.Get("platform") != "1" {
				return nil, errRelation
			}
			_, e = m.Exec("INSERT OR IGNORE INTO social_edges VALUES(?,?,'invitation',?)", m.me, id, m.now)
			return socialRow{"target_pvid": id, "utc": m.now}, e
		case "ToggleLike":
			// The permanent counter survives deletion of the person giving the like.
			// Only a new directed edge increments it. Both writes share this transaction.
			if profile["is_like"] == int64(0) {
				if _, e = m.Exec("INSERT INTO social_edges VALUES(?,?,'like',?)", m.me, id, m.now); e != nil {
					return nil, e
				}
				if _, e = m.Exec("INSERT INTO social_totals VALUES(?,1) ON CONFLICT(pvid) DO UPDATE SET likes=likes+1", id); e != nil {
					return nil, e
				}
				profile["like_cnt"] = profile["like_cnt"].(int64) + 1
				profile["is_like"] = 1
			}
		}
		return socialRow{"target_pvid": id, "cnt": profile["like_cnt"], "is_like": profile["is_like"]}, nil
	case "FriendReqAccept":
		fid := number(f, "target_friend_id")
		peer, e := m.peer(fid)
		if e != nil {
			return nil, e
		}
		if e = m.drop("DELETE FROM social_edges WHERE source_pvid=? AND target_pvid=? AND kind='request'", peer, m.me); e != nil {
			return nil, e
		}
		_, e = m.Exec("INSERT INTO friendships VALUES(?,?,?)", min(peer, m.me), max(peer, m.me), m.now)
		return socialRow{"friend_id": fid}, e
	case "FriendReqCancel", "FriendReqReject", "Unfriend", "Block", "Unblock":
		return m.batch(op, f)
	case "BlockList":
		rows, e := m.Query("SELECT a.pvid,a.nickname FROM social_edges e JOIN accounts a ON a.pvid=e.target_pvid WHERE e.source_pvid=? AND e.kind='block' ORDER BY a.pvid", m.me)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		out := []socialRow{}
		for rows.Next() {
			var peer uint32
			var name string
			if e = rows.Scan(&peer, &name); e != nil {
				return nil, e
			}
			out = append(out, socialRow{"target_pvid": peer, "target_nickname": name})
		}
		return out, rows.Err()
	case "GetList", "GetFriendReceivedCount":
		kind := number(f, "type")
		if op == "GetFriendReceivedCount" {
			kind = 3
		}
		switch kind {
		case 1:
			targets, err = ids(m.Tx, friendsSQL+" ORDER BY id", m.me, m.me)
		case 2:
			targets = []uint32{}
		case 3:
			targets, err = ids(m.Tx, "SELECT source_pvid FROM social_edges WHERE target_pvid=? AND kind='request' ORDER BY created_at,source_pvid", m.me)
		case 4:
			targets, err = ids(m.Tx, "SELECT target_pvid FROM social_edges WHERE source_pvid=? AND kind='request' ORDER BY created_at,target_pvid", m.me)
		default:
			return nil, errRelation
		}
		if op == "GetFriendReceivedCount" {
			return len(targets), err
		}
	case "GetTargetUserInfo", "GetTargetUserInfoWithAI":
		if json.Unmarshal([]byte(f.Get("list")), &targets) != nil || len(targets) < 1 || len(targets) > 100 {
			return nil, errRelation
		}
	case "FriendSearch":
		end := number(f, "end")
		key := nicknames.Key(strings.TrimSpace(f.Get("target_nick_name")))
		if end < start || end-start > 100 || key == "" || len(key) > 256 {
			return nil, errRelation
		}
		targets, err = ids(m.Tx, "SELECT a.pvid FROM player_directory a JOIN nickname_claims n ON n.pvid=a.pvid WHERE EXISTS(SELECT 1 FROM account_games g WHERE g.pvid=a.pvid AND g.app_code=?) AND a.pvid<>? AND "+noBlock+" AND instr(n.name_key,?)>0 ORDER BY a.pvid LIMIT ? OFFSET ?", m.app, m.me, m.me, m.me, key, end-start, start)
	case "GetRecommendInfo":
		var target uint32
		var n int
		err = m.QueryRow(`SELECT coalesce((SELECT target_pvid FROM social_edges WHERE source_pvid=? AND kind='recommendation'),0),
 (SELECT count(*) FROM social_edges WHERE target_pvid=? AND kind='recommendation')`, m.me, m.me).Scan(&target, &n)
		return socialRow{"recommend_info": socialRow{"target_pvid": target}, "recommender_cnt": n}, err
	case "RequestRecommend":
		if !cleared {
			return nil, errRelation
		}
		var name string
		err = m.QueryRow(`SELECT a.pvid,a.nickname FROM player_directory a JOIN nickname_claims n ON n.pvid=a.pvid
 WHERE EXISTS(SELECT 1 FROM account_games g WHERE g.pvid=a.pvid AND g.app_code=?) AND a.pvid<>? AND n.name_key=? AND `+noBlock+`
 AND NOT EXISTS(SELECT 1 FROM social_edges WHERE source_pvid=? AND kind='recommendation')
 AND EXISTS(SELECT 1 FROM accounts WHERE pvid=? AND created_at>?)`, m.app, m.me, nicknames.Key(f.Get("target_nickname")), m.me, m.me, m.me, m.me, m.now-14*86400).Scan(&id, &name)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errRelation
		}
		if err != nil {
			return nil, err
		}
		_, err = m.Exec("INSERT INTO social_edges VALUES(?,?,'recommendation',?)", m.me, id, m.now)
		return socialRow{"target_pvid": id, "target_nickname": name}, err
	case "GetRecommendRewardRefList":
		return []socialRow{}, nil
	default:
		return nil, errRelation
	}
	if err != nil {
		return nil, err
	}
	list := []socialRow{}
	seen := map[uint32]bool{}
	for _, peer := range targets {
		if peer == 0 || seen[peer] {
			continue
		}
		seen[peer] = true
		v, e := m.profile(peer)
		if errors.Is(e, sql.ErrNoRows) {
			continue
		}
		if e != nil {
			return nil, e
		}
		list = append(list, v)
	}
	result := socialRow{"list": list}
	if op == "FriendSearch" {
		result["start"] = start
		result["length"] = len(list)
	}
	return result, nil
}

func (m socialTx) peer(fid uint32) (uint32, error) {
	var id uint32
	err := m.QueryRow("SELECT CASE WHEN low=? THEN high ELSE low END FROM social_ids WHERE id=? AND (low=? OR high=?)", m.me, fid, m.me, m.me).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errRelation
	}
	return id, err
}
func (m socialTx) drop(q string, args ...any) error {
	r, err := m.Exec(q, args...)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errRelation
	}
	return nil
}
func (m socialTx) batch(op string, f url.Values) (any, error) {
	block := op == "Block" || op == "Unblock"
	key := "target_friend_id_list"
	if block {
		key = "target_list"
	}
	var selected []uint32
	if json.Unmarshal([]byte(f.Get(key)), &selected) != nil || len(selected) < 1 || len(selected) > 100 {
		return nil, errRelation
	}
	out := []socialRow{}
	for _, id := range selected {
		if id == 0 {
			return nil, errRelation
		}
		if block {
			if id == m.me {
				return nil, errRelation
			}
			var name string
			if err := m.QueryRow("SELECT a.nickname FROM accounts a JOIN account_games g USING(pvid) WHERE a.pvid=? AND g.app_code=?", id, m.app).Scan(&name); err != nil {
				return nil, errRelation
			}
			if op == "Block" {
				if _, err := m.Exec("INSERT OR IGNORE INTO social_edges VALUES(?,?,'block',?)", m.me, id, m.now); err != nil {
					return nil, err
				}
				a, b := min(id, m.me), max(id, m.me)
				if _, err := m.Exec("DELETE FROM friendships WHERE low_pvid=? AND high_pvid=?", a, b); err != nil {
					return nil, err
				}
				if _, err := m.Exec("DELETE FROM social_edges WHERE kind='request' AND ((source_pvid=? AND target_pvid=?) OR (source_pvid=? AND target_pvid=?))", a, b, b, a); err != nil {
					return nil, err
				}
				if _, err := m.Exec("DELETE FROM social_ids WHERE low=? AND high=?", a, b); err != nil {
					return nil, err
				}
			} else if err := m.drop("DELETE FROM social_edges WHERE source_pvid=? AND target_pvid=? AND kind='block'", m.me, id); err != nil {
				return nil, err
			}
			out = append(out, socialRow{"target_pvid": id, "target_nickname": name})
			continue
		}
		peer, err := m.peer(id)
		if err != nil {
			return nil, err
		}
		if op == "Unfriend" {
			err = m.drop("DELETE FROM friendships WHERE low_pvid=? AND high_pvid=?", min(peer, m.me), max(peer, m.me))
		} else {
			from, to := m.me, peer
			if op == "FriendReqReject" {
				from, to = to, from
			}
			err = m.drop("DELETE FROM social_edges WHERE source_pvid=? AND target_pvid=? AND kind='request'", from, to)
		}
		if err != nil {
			return nil, err
		}
		if err = m.drop("DELETE FROM social_ids WHERE id=?", id); err != nil {
			return nil, err
		}
	}
	if block {
		return out, nil
	}
	return socialRow{"friend_id_list": selected}, nil
}

// Read directory configuration before acquiring SQLite's single connection.
func (s *Service) newContext(ctx context.Context, id uint32, world int32) (socialRow, error) {
	result := socialRow{"world_id": world, "pvid": id, "platform_manda_allowed": false}
	if s.PlatformMandaEnabled {
		state, e := s.Servers(ctx)
		if e != nil {
			return nil, e
		}
		result["platform_manda_allowed"] = state.Servers[world].SupportsPlatformManda
	}
	return result, nil
}
func fillContext(tx *sql.Tx, id uint32, world int32, result socialRow, omitFriends bool) error {
	var vip uint32
	if e := tx.QueryRow("SELECT coalesce((SELECT vip_exp FROM account_vip WHERE pvid=?),0)", id).Scan(&vip); e != nil {
		return e
	}
	result["vip_exp"] = vip
	if omitFriends {
		return nil
	}
	rows, e := tx.Query("SELECT f.id,coalesce(v.vip_exp,0) FROM ("+friendsSQL+") f JOIN account_visits a ON a.pvid=f.id AND a.server_id=? LEFT JOIN account_vip v ON v.pvid=f.id ORDER BY f.id", id, id, world)
	if e != nil {
		return e
	}
	defer rows.Close()
	peers := map[uint32]uint32{}
	for rows.Next() {
		var peer, level uint32
		if e = rows.Scan(&peer, &level); e != nil {
			return e
		}
		peers[peer] = level
	}

	result["friend_vip"] = peers
	return rows.Err()
}
func socialExport(tx *sql.Tx, id uint32) (socialRow, error) {
	peers, e := ids(tx, friendsSQL+" ORDER BY id", id, id)
	if e != nil {
		return nil, e
	}
	var vip, likes uint32
	var daily string
	if e = tx.QueryRow("SELECT coalesce((SELECT vip_exp FROM account_vip WHERE pvid=?),0),coalesce((SELECT likes FROM social_totals WHERE pvid=?),0),coalesce((SELECT utc_day FROM veteran_daily WHERE pvid=?),'')", id, id, id).Scan(&vip, &likes, &daily); e != nil {
		return nil, e
	}
	rows, e := tx.Query("SELECT kind,target_pvid,created_at FROM social_edges WHERE source_pvid=? ORDER BY kind,target_pvid", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	edges := []socialRow{}
	for rows.Next() {
		var k string
		var peer uint32
		var created int64
		if e = rows.Scan(&k, &peer, &created); e != nil {
			return nil, e
		}
		edges = append(edges, socialRow{"kind": k, "target_pvid": peer, "created_at": created})
	}
	out := socialRow{"friends": peers, "outgoing": edges, "like_count": likes, "vip_exp": vip}
	var goalDay string
	if e = tx.QueryRow("SELECT coalesce((SELECT utc_day FROM veteran_goals WHERE pvid=?),'')", id).Scan(&goalDay); e != nil {
		return nil, e
	}
	if goalDay != "" {
		out["last_veteran_goals_day"] = goalDay
	}
	if daily != "" {
		out["last_veteran_sign_in_day"] = daily
	}
	return out, rows.Err()
}
