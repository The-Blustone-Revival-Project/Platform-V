// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/exportsign"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPrivacyRegistry(t *testing.T) {
	raw, err := os.ReadFile("../../config/service-messages.example.json")
	if err != nil {
		t.Fatal(err)
	}
	subs, err := ParseMessageSubscriptions(raw, "_SR")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(string(raw), `"role":"event"`, `"role":"fulfillment"`, 1), strings.Replace(string(raw), `"role":"event"`, `"role":"../admin"`, 1), strings.Replace(string(raw), `"server_ids":[4]`, `"server_ids":[4,8]`, 1)} {
		if _, err = ParseMessageSubscriptions([]byte(bad), "_SR"); err == nil {
			t.Fatal("unsafe configuration accepted")
		}
	}
	s := fixture(t)
	enableMessages(t, s)
	s.Messages = subs
	ctx := t.Context()
	worlds, err := s.Servers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	history := []Visit{{ServerID: 4}, {ServerID: 4}}
	c, err := s.planExport(s.now(), history, false, worlds)
	if err != nil || len(c.Parts) != 4 {
		t.Fatal(c, err)
	}
	other, err := s.planExport(s.now(), []Visit{{ServerID: 8}}, true, worlds)
	if err != nil || len(other.Parts) != 2 {
		t.Fatal("exposed unvisited world", err)
	}
	for _, part := range c.Parts[2:] {
		for name, sub := range subs.Services {
			if part.matches(sub) != (part.Recipient == name) {
				t.Fatal("wrong contribution boundary", name)
			}
		}
	}
	var tasks []serviceMessage
	req := Request{ID: "test", PVID: 42}
	err = s.Store.Transaction(ctx, func(tx *sql.Tx) error {
		if err := s.enqueueErasures(ctx, tx, &req, "", history, false, worlds); err != nil {
			return err
		}
		return s.messageTx(ctx, tx, func(q *messageState) error {
			if len(q.Events) != 3 {
				t.Fatal("missing or duplicate erasure")
			}
			for _, m := range q.Events {
				tasks = append(tasks, m)
				if m.Subject != "42" || m.ServerID != 4 {
					t.Fatal("bad subject")
				}
				for name := range subs.Services {
					if s.messageAuthorized(name, m) != (m.Recipient == name) {
						t.Fatal("wrong erasure boundary", name)
					}
				}
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	// A broker receipt belongs to just one participant. A successful
	// submission alone never completes an erasure.
	seen := map[string]bool{}
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/export-results/claim" {
			w.WriteHeader(204)
			return
		}
		if strings.Contains(r.URL.Path, "/receipts/") {
			fmt.Fprint(w, `{"id":"accepted","state":"done"}`)
			return
		}
		var msg struct{ Payload map[string]string }
		if json.NewDecoder(r.Body).Decode(&msg) != nil {
			t.Error("missing payload")
			w.WriteHeader(400)
			return
		}
		role := strings.Split(msg.Payload["type"], ".")[0]
		if role == "event" || role == "fulfillment" {
			prefix := "account-delete-"
			if strings.HasSuffix(msg.Payload["type"], ".export.v1") {
				prefix = "export-"
			}
			if r.URL.Path != "/"+prefix+role+"-world-4/submit" || msg.Payload["pvid"] == "" || msg.Payload["discord_user_id"] != "" {
				t.Error("wrong routing", r.URL.Path)
			}
			seen[prefix+role] = true
		}
		fmt.Fprint(w, `{"id":"accepted"}`)
	}))
	defer broker.Close()
	client := &privacyClient{broker.Client(), broker.URL + "/"}
	s.Privacy = &PrivacyQueues{deletion: client, export: client}
	readMessage := func(id string) (m serviceMessage) {
		if err := s.serviceMessageChange(ctx, func(q *messageState) error { m = q.Events[id]; return nil }); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, task := range tasks {
		if err = s.relayErasure(ctx, task); err != nil {
			t.Fatal(err)
		}
		pending := readMessage(task.ID)
		if pending.Status != "pending" || pending.Job == "" {
			t.Fatal("premature completion")
		}
		if err = s.relayErasure(ctx, pending); err != nil {
			t.Fatal(err)
		}
		if done := readMessage(task.ID); done.Status != "completed" || done.Subject != "" {
			t.Fatal("missing erasure receipt")
		}
	}
	// Use the actual authenticated contribution handler and verify the
	// resulting signed ZIP, including both independent service folders.
	user := link(t, s, "2001")
	id, _ := token()
	c.Started = true
	for _, part := range c.Parts {
		subs.Identities["spiffe://test/"+part.Recipient] = part.Recipient
	}
	err = s.change(ctx, func(st *State, _ *sql.Tx) error {
		st.Requests[id] = Request{ID: id, Owner: "2001", PVID: user.PVID, Kind: "export", PVStatus: "pending", CreatedAt: s.now(), Collection: c, Export: json.RawMessage(`{"pvid":123}`)}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.collectExports(ctx); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 4 {
		t.Fatal("missing service jobs", seen)
	}
	upload := func(i int, actor string) int {
		req := serviceRequest("export", `{"part_id":"`+c.Parts[i].ID+`","status":"completed","data":{"ok":true}}`, actor)
		w := httptest.NewRecorder()
		ServiceMessageHandler{Service: s}.ServeHTTP(w, req)
		return w.Code
	}
	if upload(2, c.Parts[3].Recipient) != 410 {
		t.Fatal("cross-service contribution")
	}
	for i, part := range c.Parts {
		if upload(i, part.Recipient) != 200 {
			t.Fatal("rejected contribution", part.Role)
		}
	}
	var result Request
	if err = s.change(ctx, func(st *State, _ *sql.Tx) error { result = st.Requests[id]; return nil }); err != nil {
		t.Fatal(err)
	}
	key, _ := exportsign.LoadPublic(s.ExportSigner.PublicPEM())
	manifest, _, err := verifyDelivery(result.SignedExport, key, s.PublicURL)
	if err != nil || !manifest.Complete {
		t.Fatal(err)
	}
	for _, role := range []string{"event", "fulfillment"} {
		member(t, result.SignedExport, "Worlds/4/Service-"+role+"/Export.json")
	}
	if c.Parts[2].Role != "event" || c.Parts[3].Role != "fulfillment" {
		t.Fatal(c.Parts)
	}
}
