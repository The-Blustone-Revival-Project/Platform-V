// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/mailbox"
	"blustone-platformv/internal/registry"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type supplyTestWorld struct{ mailbox.Destination }

func (supplyTestWorld) OwnerID() string { return "2001" }
func (supplyTestWorld) CheckSupply(context.Context, int32, uint32) (bool, int64, map[string]string, error) {
	return true, 604800, map[string]string{"GC2": "Recruitment Request", "AIRSHIP_TICKET": "Helium"}, nil
}
func TestOwnerSupplies(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "3001")
	configureTestValidator(t, s, true)
	command(t, s, "3001", "name", func(st *State, tx *sql.Tx) (any, error) {
		if _, err := tx.Exec("INSERT INTO account_visits(pvid,server_id,first_at,last_at) VALUES(?,4,1,1)", v.PVID); err != nil {
			return nil, err
		}
		return nil, s.Store.AssignNicknameTx(ctx, tx, v.PVID, "MoonRider", false, "natara", `{"decision_id":"ok","model":"test","policy_version":"1"}`, s.now())
	})
	s.Mail = &mailbox.Service{Worlds: map[int32]mailbox.Destination{4: supplyTestWorld{}}, Authorize: s.Registry.AuthorizeValidator}
	jobs := 0
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Payload map[string]string
			TTL     int `json:"ttl_seconds"`
		}
		if json.NewDecoder(r.Body).Decode(&b) != nil || r.URL.Path != "/supply-world-4/submit" || len(b.Payload) != 12 || b.Payload["items"] != "AIRSHIP_TICKET:2,GC2:3" || b.Payload["message"] != "Thanks!" || b.Payload["pvid"] != fmt.Sprint(v.PVID) || b.Payload["authority"] != supplyAuthority(4, "2001") || b.TTL != 300 {
			t.Error(b)
		}
		jobs++
		fmt.Fprint(w, `{"id":"abc"}`)
	}))
	defer broker.Close()
	s.Privacy = &PrivacyQueues{producer: &privacyClient{broker.Client(), broker.URL + "/"}}
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	call := func(actor, body string, want int) string {
		r := trustedRequest("POST", "me/world-supplies", body, actor)
		r.Header.Set("Idempotency-Key", "supply-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%d want %d: %s", w.Code, want, w.Body.String())
		}
		var out struct{ Data map[string]any }
		json.Unmarshal(w.Body.Bytes(), &out)
		if strings.Contains(body, `"audience":"catalog"`) && want == 200 && !strings.Contains(w.Body.String(), `"GC2":"Recruitment Request"`) {
			t.Fatal("missing catalog")
		}
		proof, _ := out.Data["confirm"].(string)
		return proof
	}
	body := `{"server_id":4,"audience":"player","nickname":"moonrider","items":{"GC2":3,"AIRSHIP_TICKET":2},"message":"Thanks!","fuel":45,"free_manda":20}`
	call("2001", `{"server_id":4,"audience":"catalog"}`, 200)
	call("1001", `{"server_id":4,"audience":"catalog"}`, 403)
	call("1001", body, 403)
	call("3001", body, 403)
	call("2001", `{"server_id":4,"audience":"logins","fuel":1}`, 422)
	call("2001", `{"server_id":4,"audience":"all","fuel":1,"iap":10}`, 422)
	call("2001", `{"server_id":4,"audience":"all","fuel":1}`, 200)
	now := s.now().Unix()
	window := fmt.Sprintf(`{"server_id":4,"audience":"all","starts_at":%d,"ends_at":%d,"fuel":1}`, now+60, now+120)
	preview := call("2001", window, 200)
	call("2001", fmt.Sprintf(`{"server_id":4,"audience":"all","ends_at":%d,"fuel":1}`, now+60), 200)
	call("2001", fmt.Sprintf(`{"server_id":4,"audience":"all","starts_at":%d,"ends_at":%d,"fuel":1,"confirm":"%s"}`, now+60, now+121, preview), 409)
	call("2001", fmt.Sprintf(`{"server_id":4,"audience":"all","starts_at":%d,"ends_at":%d,"fuel":1}`, now+60, now+60), 422)
	event := fmt.Sprintf(`{"server_id":4,"audience":"login","starts_at":%d,"ends_at":%d,"fuel":1}`, now+60, now+3600)
	token := call("2001", event, 200)
	call("2001", fmt.Sprintf(`{"server_id":4,"audience":"login","ends_at":%d,"fuel":1,"confirm":"%s"}`, now+3600, token), 409)
	call("2001", fmt.Sprintf(`{"server_id":4,"audience":"login","ends_at":%d,"fuel":1}`, now), 422)
	call("2001", `{"server_id":4,"audience":"all","ends_at":123,"fuel":1}`, 422)
	call("2001", `{"server_id":4,"audience":"all","items":{"GC2":2}}`, 200)
	call("2001", `{"server_id":4,"audience":"all","items":{"unknown":2}}`, 422)
	call("2001", `{"server_id":4,"audience":"all","items":{"GC2":0}}`, 422)
	proof := call("2001", body, 200)
	confirmed := strings.TrimSuffix(body, "}") + `,"confirm":"` + proof + `"}`
	call("2001", strings.Replace(confirmed, "GC2\":3", "GC2\":4", 1), 409)
	call("2001", strings.Replace(confirmed, "45", "46", 1), 409)
	call("2001", strings.Replace(confirmed, "Thanks!", "Other", 1), 409)
	call("2001", strings.Replace(body, "Thanks!", "<markup>", 1), 422)
	call("2001", confirmed, 200)
	if jobs != 1 {
		t.Fatal(jobs)
	}
}

func TestOwnerWorldMail(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	v := link(t, s, "3001")
	configureTestValidator(t, s, true)
	command(t, s, "3001", "name", func(st *State, tx *sql.Tx) (any, error) {
		if _, err := tx.Exec("INSERT INTO account_visits(pvid,server_id,first_at,last_at) VALUES(?,4,1,1)", v.PVID); err != nil {
			return nil, err
		}
		return nil, s.Store.AssignNicknameTx(ctx, tx, v.PVID, "MoonRider", false, "natara", `{"decision_id":"ok","model":"test","policy_version":"1"}`, s.now())
	})
	s.Mail = &mailbox.Service{Store: s.Store, App: "_SR"}
	h := Handler{Service: s, Identities: registry.Identities{"spiffe://blustone.local/natara": {"manage"}}}
	call := func(actor, body string, want int) string {
		r := trustedRequest("POST", "me/world-mail", body, actor)
		r.Header.Set("Idempotency-Key", "supply-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%d want %d: %s", w.Code, want, w.Body.String())
		}
		var out struct{ Data map[string]any }
		json.Unmarshal(w.Body.Bytes(), &out)
		proof, _ := out.Data["confirm"].(string)
		return proof
	}
	body := `{"server_id":4,"audience":"player","nickname":"MoonRider","content":"Welcome!"}`
	call("1001", body, 403)
	call("3001", body, 403)

	call("2001", strings.Replace(body, "Welcome!", "<bad>", 1), 422)
	call("2001", strings.Replace(body, "}", `,"attachment":{}}`, 1), 422)
	call("2001", body, 403)
	owner := link(t, s, "2001")
	command(t, s, "2001", "nickname", func(st *State, tx *sql.Tx) (any, error) {
		return nil, s.Store.AssignNicknameTx(ctx, tx, owner.PVID, "Windy", false, "natara", "", s.now())
	})
	call("2001", strings.Replace(body, "MoonRider", "other", 1), 404)
	proof := call("2001", body, 200)
	if proof == "" {
		t.Fatal("missing preview")
	}
	confirmed := strings.TrimSuffix(body, "}") + `,"confirm":"` + proof + `"}`
	call("2001", strings.Replace(confirmed, "Welcome!", "Changed", 1), 409)
	call("2001", confirmed, 200)
	call("2001", confirmed, 200)
	if err := s.Mail.DeliverBatch(ctx, s.now().Unix(), s.authorizeMail); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		var n int
		err := tx.QueryRow("SELECT count(*) FROM player_mail WHERE recipient_pvid=? AND sender_pvid=?", v.PVID, owner.PVID).Scan(&n)
		if n != 1 {
			t.Fatal(n, err)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
