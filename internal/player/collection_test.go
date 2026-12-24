// SPDX-License-Identifier: GPL-3.0-only
package player

import (
	"blustone-platformv/internal/exportsign"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportCollection(t *testing.T) {
	for _, mode := range []string{"early", "deadline", "declined", "broker"} {
		t.Run(mode, func(t *testing.T) {
			root := os.Getenv("TEST_EXPORT_QUEUE_DIR")
			if mode == "broker" && root == "" {
				t.Skip("isolated queue only")
			}
			ctx := context.Background()
			s := fixture(t)
			enableMessages(t, s)
			for k, v := range s.Messages.Services {
				v.Exports = true
				s.Messages.Services[k] = v
			}
			user := link(t, s, "2001")
			now := s.now()
			s.Now = func() time.Time { return now }
			if mode == "broker" {
				s.ExportWindow = 3 * time.Second
				now = time.Now().UTC()
			}
			worlds, err := s.Servers(ctx)
			if err != nil {
				t.Fatal(err)
			}
			c, e := s.planExport(now, []Visit{{ServerID: 4}}, false, worlds)
			if e != nil {
				t.Fatal(e)
			}
			c.Started = true
			id, _ := token()
			run := func(fn func(*State)) {
				t.Helper()
				if e := s.change(ctx, func(st *State, _ *sql.Tx) error { fn(st); return nil }); e != nil {
					t.Fatal(e)
				}
			}
			run(func(st *State) {
				st.Requests[id] = Request{ID: id, Owner: "2001", PVID: user.PVID, PVStatus: "pending", Kind: "export", CreatedAt: now, Collection: c, Export: json.RawMessage(`{"pvid":123}`)}
			})
			read := func() (r Request) { run(func(st *State) { r = st.Requests[id] }); return }
			upload := func(i int, actor, status string) int {
				data := ""
				if status == "completed" {
					data = `,"data":{"ok":true}`
				}
				req := serviceRequest("export", `{"part_id":"`+c.Parts[i].ID+`","status":"`+status+`"`+data+`}`, actor)
				w := httptest.NewRecorder()
				ServiceMessageHandler{Service: s}.ServeHTTP(w, req)
				return w.Code
			}
			if mode == "broker" {
				s.Privacy, e = NewPrivacyQueues("https://127.0.0.1:19443", filepath.Join(root, "pv", "ca.crt"), func(k string) string {
					role, kind, _ := strings.Cut(strings.TrimPrefix(k, "ACCOUNT_QUEUE_"), "_")
					return filepath.Join(root, strings.ToLower(role), map[string]string{"CERT": "client.crt", "KEY": "client.key"}[kind])
				})
				if e != nil {
					t.Fatal(e)
				}
				if e = s.collectExports(ctx); e != nil {
					t.Fatal(e)
				}
			}
			if upload(1, "chat", "completed") != 410 || upload(0, "chat", "completed") != 200 || read().PVStatus != "pending" {
				t.Fatal("recipient isolation or early close")
			}
			if mode == "broker" {
				for role, name := range map[string]string{"chat": "export-chat", "world-4": "export-world-4"} {
					dir := filepath.Join(root, role)
					pub, e := NewNoticePublisher("https://127.0.0.1:19443", filepath.Join(dir, "ca.crt"), filepath.Join(dir, "client.crt"), filepath.Join(dir, "client.key"))
					if e != nil {
						t.Fatal(e)
					}
					client := privacyClient{pub.client, s.Privacy.export.base}
					j, e := client.call(ctx, name+"/claim", "", map[string]int{"lease_seconds": 30})
					if e != nil || j.ID == "" {
						t.Fatal("no contribution job", e)
					}
					if role == "chat" {
						if j.Payload["discord_user_id"] != "2001" || len(j.Payload) != 3 {
							t.Fatal("wrong projection")
						}
						if _, e = client.call(ctx, name+"/jobs/"+j.ID+"/ack", "", map[string]string{"lease": j.Lease}); e != nil {
							t.Fatal(e)
						}
					}
				}
				// Expire the unacknowledged world at the broker, keeping PV's own clock frozen.
				time.Sleep(4 * time.Second)
				if e = s.collectExports(ctx); e != nil {
					t.Fatal(e)
				}
			} else if mode == "deadline" {
				now = now.Add(5 * time.Minute)
				if e = s.expireExports(ctx); e != nil {
					t.Fatal(e)
				}
			} else {
				status := "completed"
				if mode == "declined" {
					status = "declined"
				}
				if upload(1, "game", status) != 200 {
					t.Fatal("upload rejected")
				}
			}
			result := read()
			key, _ := exportsign.LoadPublic(s.ExportSigner.PublicPEM())
			_, raw, e := exportsign.Verify(result.SignedExport, key, s.PublicURL)
			if e != nil {
				t.Fatal(e)
			}
			var report struct {
				Complete      bool
				Contributions []struct{ Status string }
			}
			if json.Unmarshal(raw, &report) != nil || report.Complete != (mode == "early") || len(report.Contributions) != 2 || report.Contributions[1].Status != map[string]string{"deadline": "expired", "early": "completed", "declined": "declined", "broker": "expired"}[mode] {
				t.Fatal("invalid report", report)
			}
			if upload(1, "game", "completed") == 200 && mode != "early" {
				t.Fatal("late overwrite")
			}
			if string(read().SignedExport) != string(result.SignedExport) {
				t.Fatal("changed signature")
			}
		})
	}
}
