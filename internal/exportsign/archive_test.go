// SPDX-License-Identifier: GPL-3.0-only
package exportsign

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestArchiveIntegrity(t *testing.T) {
	signer, pub := testSigner(t)
	now := time.Now().UTC()
	const issuer = "https://accounts.example"
	text := json.RawMessage(`{"platform":{"nickname":"<script>alert(1)</script>","pvid":42,"statistics":{"days_adventuring":7},"social":{"vip_exp":20},"unknown":9007199254740993},"complete":false,"server_history_complete":true,"contributions":[{"service":"world","server_id":2,"status":"expired"},{"service":"world","server_id":3,"status":"completed","data":{"hero":"雪"}},{"service":"chat","status":"completed","data":{"feedback":[],"authored_prompts":[],"future":true}},{"service":"game-chat","status":"completed","data":{"Messages":[],"Stats":[]}}]}`)
	delivery, err := signer.Archive(issuer, "example", now, now, text)
	if err != nil {
		t.Fatal(err)
	}
	var d ArchiveEnvelope
	if json.Unmarshal(delivery, &d) != nil || d.Complete || d.Format != ArchiveFormat {
		t.Fatal("bad envelope")
	}
	m, _, err := VerifyArchive(d.Archive, pub, issuer)
	if err != nil || m.Complete || m.Scope != "combined" || len(m.Contributions) != 4 {
		t.Fatal(m, err)
	}
	if _, _, err = VerifyArchive(d.Archive, pub, issuer+"/wrong"); err == nil {
		t.Fatal("issuer ignored")
	}
	zr, err := zip.NewReader(bytes.NewReader(d.Archive), int64(len(d.Archive)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{}
	for _, f := range zr.File {
		r, e := f.Open()
		if e != nil {
			t.Fatal(e)
		}
		entries[f.Name], e = io.ReadAll(r)
		r.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
	for _, n := range []string{"README.txt", "Index.html", "Platform/Statistics.json", "Platform/Social.json", "Natara/Export.json", "Natara/Feedback.json", "Natara/Conversations.json", "Worlds/3/Export.json", "GameChat/Messages.json", "GameChat/Statistics.json"} {
		if len(entries[n]) == 0 {
			t.Errorf("missing %s", n)
		}
	}
	if bytes.Contains(entries["Index.html"], []byte("<script>")) || !bytes.Contains(entries["Index.html"], []byte("Days adventuring<b>7")) || !bytes.Contains(entries["Platform/Account.json"], []byte("9007199254740993")) || !bytes.Contains(entries["README.txt"], []byte("expired")) {
		t.Fatal("invalid report")
	}
	for _, tc := range []string{"repack", "changed", "missing", "extra", "duplicate", "case", "unsafe", "manifest", "signature"} {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		add := func(name string, data []byte) {
			w, e := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(data); e != nil {
				t.Fatal(e)
			}
		}
		for n, data := range entries {
			if tc == "missing" && n == "README.txt" {
				continue
			}
			if tc == "changed" && n == "Index.html" || tc == "manifest" && n == "manifest.json" || tc == "signature" && n == "manifest.sig" {
				data = []byte("modified")
			}
			add(n, data)
		}
		switch tc {
		case "extra":
			add("unknown.txt", nil)
		case "duplicate":
			add("Index.html", nil)
		case "case":
			add("index.html", nil)
		case "unsafe":
			add("../file", nil)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if _, _, err := VerifyArchive(b.Bytes(), pub, issuer); (err == nil) != (tc == "repack") {
			t.Fatal(tc, err)
		}
	}
}
