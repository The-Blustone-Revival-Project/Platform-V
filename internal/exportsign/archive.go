// SPDX-License-Identifier: GPL-3.0-only
package exportsign

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ArchiveEnvelope is only for encrypted storage and the JSON-only bot bridge.
// The player's file is the decoded ZIP. Only the signed manifest is authoritative.
type ArchiveEnvelope struct {
	Format   string `json:"format"`
	Complete bool   `json:"complete"`
	Archive  []byte `json:"archive_base64"`
}

const ArchiveFormat = "blustone-zip-v2"
const MaxExpandedBytes = 64 << 20
const maxFiles = 2048
const maxManifest = 1 << 20

var badArchive = errors.New("invalid or oversized export archive")

type Entry struct {
	Path   string `json:"path"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

var serviceRole = regexp.MustCompile("^[a-z][a-z0-9-]{0,23}$")

func ValidServiceRole(role string) bool { return serviceRole.MatchString(role) }

type Contribution struct {
	Role    string          `json:"role,omitempty"`
	Service string          `json:"service"`
	Server  int32           `json:"server_id,omitempty"`
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data,omitempty"`
}
type Manifest struct {
	Metadata
	Generated     time.Time      `json:"generated_at"`
	Scope         string         `json:"scope"`
	Complete      bool           `json:"complete"`
	History       bool           `json:"server_history_complete"`
	Contributions []Contribution `json:"contributions"`
	Files         []Entry        `json:"files"`
}
type files map[string][]byte

func (f files) pretty(name string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	// Bound whitespace amplification from deeply nested partner data.
	// Walk valid JSON without interpreting brackets inside strings.
	depth, quoted, escape := 0, false, false
	estimate := len(raw)
	for _, c := range raw {
		if escape {
			escape = false
			continue
		}
		if quoted && c == 92 {
			escape = true
			continue
		}
		if c == '"' {
			quoted = !quoted
			continue
		}
		if !quoted {
			switch c {
			case '[', '{':
				depth++
			case ']', '}':
				depth--
			}
		}
		if !quoted && (c == ',' || c == '[' || c == ']' || c == '{' || c == '}' || c == ':') {
			estimate += 2*depth + 3
		}
		// Keep an unusually deep or dense document compact instead of
		// letting cosmetic whitespace exhaust the archive budget.
		if depth > 64 || estimate > len(raw)*5+4096 {
			f[name] = raw
			return nil
		}
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return err
	}
	buf.WriteByte('\n')
	f[name] = buf.Bytes()
	return nil
}

// All paths come from PV, never from user names, partner keys or world titles.
// Unknown fields stay in the service's own JSON file.
func (f files) split(root string, raw json.RawMessage, groups map[string][]string) error {
	var data map[string]json.RawMessage
	if json.Unmarshal(raw, &data) != nil || data == nil {
		return badArchive
	}
	if root == "Platform" {
		for key, file := range map[string]string{"profile_photo_png_base64": "Avatar.png", "profile_photo_512_png_base64": "Avatar-512.png"} {
			if value, ok := data[key]; ok {
				var png []byte
				if json.Unmarshal(value, &png) != nil {
					return badArchive
				}
				if len(png) > 0 {
					f["Platform/Profile/"+file] = png
				}
				delete(data, key)
			}
		}
	}
	for name, keys := range groups {
		group := map[string]json.RawMessage{}
		for _, k := range keys {
			if v, ok := data[k]; ok {
				group[k] = v
				delete(data, k)
			}
		}
		if len(group) > 0 {
			if err := f.pretty(root+"/"+name+".json", group); err != nil {
				return err
			}
		}
	}
	leaf := "Export"
	if root == "Platform" {
		leaf = "Account"
	}
	if len(data) > 0 || leaf == "Account" {
		return f.pretty(root+"/"+leaf+".json", data)
	}
	return nil
}

func (s *Signer) Archive(issuer, id string, created, generated time.Time, raw json.RawMessage) (json.RawMessage, error) {
	if issuer == "" || id == "" || created.IsZero() || generated.IsZero() || len(raw) > MaxPackageBytes || !json.Valid(raw) {
		return nil, badArchive
	}
	var aggregate struct {
		Platform      json.RawMessage
		Complete      bool
		History       bool `json:"server_history_complete"`
		Contributions []Contribution
	}
	if err := json.Unmarshal(raw, &aggregate); err != nil {
		return nil, err
	}
	m := Manifest{Metadata: Metadata{Algorithm: "Ed25519", Type: "blustone-export+zip", KeyID: KeyID(s.key.Public().(ed25519.PublicKey)), Issuer: issuer, ExportID: id, Created: created.UTC(), Schema: 2}, Generated: generated.UTC(), Scope: "platform-v", Complete: true, History: true, Contributions: []Contribution{}}
	if len(aggregate.Platform) > 0 {
		raw = aggregate.Platform
		m.Scope = "combined"
		m.Complete = aggregate.Complete && aggregate.History
		m.History = aggregate.History
		m.Contributions = aggregate.Contributions
	}
	f := files{}
	if err := f.split("Platform", raw, map[string][]string{
		"Statistics":  {"statistics", "server_access", "account_login_history_since_creation"},
		"Preferences": {"country_code", "country_change_used", "supply_time", "notification_preferences", "game_notification_preferences", "preferred_world_id"},
		"Social":      {"social"}, "Mail": {"mail"}, "Notifications": {"notifications"}, "OwnedServers": {"owned_servers"}, "Requests": {"prior_requests"},
	}); err != nil {
		return nil, err
	}
	var account struct {
		History  *bool `json:"account_login_history_since_creation"`
		Nickname string
		Display  string `json:"display_name"`
		PVID     uint32
	}
	if json.Unmarshal(raw, &account) != nil {
		return nil, badArchive
	}
	if m.Scope == "platform-v" && account.History != nil {
		m.History = *account.History
	}
	if account.Nickname == "" {
		account.Nickname = account.Display
	}
	var summary strings.Builder
	fmt.Fprintf(&summary, "Blustone · Personal data export\nGenerated %s\nScope: %s\n\nPlatform-V: completed\n", m.Generated.Format(time.RFC3339), m.Scope)
	gameChats := 0
	for i := range m.Contributions {
		part := &m.Contributions[i]
		root := "Natara"
		fields := map[string][]string{"Feedback": {"feedback"}, "Conversations": {"authored_prompts"}}
		switch part.Service {
		case "game-chat":
			gameChats++
			root = "GameChat"
			if gameChats > 1 {
				root = fmt.Sprintf("GameChat-%d", gameChats)
			}
			fields = map[string][]string{"Messages": {"Messages", "messages"}, "Statistics": {"Stats", "stats"}}
		case "world-service":
			if part.Server <= 0 || !ValidServiceRole(part.Role) {
				return nil, badArchive
			}
			root = fmt.Sprintf("Worlds/%d/Service-%s", part.Server, part.Role)
			fields = nil
		case "world":
			if part.Server <= 0 {
				return nil, badArchive
			}
			root = fmt.Sprintf("Worlds/%d", part.Server)
			fields = nil
		case "chat":
		default:
			return nil, badArchive
		}
		fmt.Fprintf(&summary, "%s: %s\n", root, part.Status)
		if part.Status == "completed" {
			if err := f.split(root, part.Data, fields); err != nil {
				return nil, err
			}
		} else {
			m.Complete = false
		}
		part.Data = nil
	}
	if !m.History {
		summary.WriteString("Older world visits may be missing.\n")
	}
	if !m.Complete {
		summary.WriteString("Incomplete export. Some services could not contribute.\n")
	}
	if m.Scope == "platform-v" {
		summary.WriteString("This copy covers your platform account only. Game data is stored separately.\n")
	}
	summary.WriteString("\nKeep this file private. It is signed but not encrypted. Extract the entire ZIP and open Index.html offline. JSON files contain the detailed records. World folders use numeric server IDs. Verify the original archive using export-sign and a separately trusted public key. A signature confirms issuance, not current ownership or recoverability.\n")
	f["README.txt"] = []byte(summary.String())
	if err := f.report(account.Nickname, account.PVID, summary.String()); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	total := 0
	write := func(name string, b []byte) error {
		total += len(b)
		if total > MaxExpandedBytes || len(f)+2 > maxFiles {
			return badArchive
		}
		w, e := z.Create(name)
		if e != nil {
			return e
		}
		_, e = w.Write(b)
		return e
	}
	for _, name := range f.names() {
		if e := write(name, f[name]); e != nil {
			return nil, e
		}
		m.Files = append(m.Files, entry(name, f[name]))
	}
	manifest, e := json.MarshalIndent(m, "", "  ")
	if e != nil || len(manifest) > maxManifest {
		return nil, badArchive
	}
	if e = write("manifest.json", manifest); e != nil {
		return nil, e
	}
	if e = write("manifest.sig", ed25519.Sign(s.key, manifest)); e != nil {
		return nil, e
	}
	if e = z.Close(); e != nil || buf.Len() > MaxPackageBytes {
		return nil, badArchive
	}
	return json.Marshal(ArchiveEnvelope{ArchiveFormat, m.Complete, buf.Bytes()})
}
func (f files) names() []string {
	names := make([]string, 0, len(f))
	for k := range f {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}
func entry(name string, b []byte) Entry {
	h := sha256.Sum256(b)
	return Entry{name, len(b), hex.EncodeToString(h[:])}
}

func (f files) report(name string, id uint32, summary string) error {
	var b bytes.Buffer
	avatar := f["Platform/Profile/Avatar-512.png"]
	if len(avatar) == 0 {
		avatar = f["Platform/Profile/Avatar.png"]
	}
	// Use only a fixed data URL scheme. Names, text and JSON go through
	// html/template. No scripts, remote fonts or player-supplied links.
	var stats struct {
		Statistics *struct {
			Age    int64 `json:"account_age_days"`
			Days   int64 `json:"days_adventuring"`
			Worlds int   `json:"worlds_visited"`
			Visits []struct {
				World int       `json:"server_id"`
				First time.Time `json:"first_at"`
				Last  time.Time `json:"last_at"`
			} `json:"world_timeline"`
		} `json:"statistics"`
	}
	if data := f["Platform/Statistics.json"]; data != nil {
		if err := json.Unmarshal(data, &stats); err != nil {
			return err
		}
	}
	err := offline.Execute(&b, struct {
		Name           string
		ID             uint32
		Summary, Photo string
		Stats          any
		Paths          []string
	}{name, id, summary, base64.StdEncoding.EncodeToString(avatar), stats.Statistics, f.names()})
	if err == nil {
		f["Index.html"] = b.Bytes()
	}
	return err
}

var offline = template.Must(template.New("report").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; base-uri 'none'; form-action 'none'">
<title>Blustone · My adventure</title>
<style>body{margin:auto;padding:5vw;max-width:800px;background:linear-gradient(120deg,#e5f6ff,#fff2fa);color:#22365a;font:16px/1.6 system-ui,sans-serif}header,section{padding:1.4rem;margin:1em 0;border-radius:20px;background:#ffffffed;border:1px solid #ccdffa}header{border-top:5px solid #65bbfc}strong{letter-spacing:.15em;color:#5755a4}img{float:right;width:20%;max-width:110px;border-radius:22%}h1,h2{margin:.25em 0;line-height:1.2}pre{font:inherit;white-space:pre-wrap}body,pre{overflow-wrap:anywhere}a{color:#354eae}li{margin:.4em 0}summary{cursor:pointer}header{display:flow-root}.stats{display:flex;flex-wrap:wrap;gap:12px}.stats div{flex:1;min-width:120px;padding:1em;border-radius:16px;background:#ecf6ff}.stats div:nth-child(2){background:#fff0f5}.stats div:nth-child(3){background:#fff6df}.stats b{display:block;font-size:2em;color:#375aa9}</style>
</head><body><strong>BLUSTONE</strong>
<header>{{if .Photo}}<img src="data:image/png;base64,{{.Photo}}" alt="Profile picture">{{end}}
<h1>{{.Name}}</h1>Player ID {{.ID}}</header>
<section><h2>Your export</h2><pre>{{.Summary}}</pre></section>
{{with .Stats}}<section><h2>Your adventures</h2>
<div class="stats"><div>Days since joining<b>{{.Age}}</b></div><div>Days adventuring<b>{{.Days}}</b></div><div>Worlds explored<b>{{.Worlds}}</b></div></div>
{{if .Visits}}<h3>World visits · UTC</h3><ul>{{range .Visits}}<li>World {{.World}} · First visited {{.First.Format "Jan 2, 2006"}} · Last visited {{.Last.Format "Jan 2, 2006"}}</li>{{end}}</ul>{{end}}</section>{{end}}
<section><h2>Your files</h2><ul>{{range .Paths}}<li><a href="{{.}}">{{.}}</a></li>{{end}}</ul></section></body></html>`))

// VerifyArchive never extracts paths. Authenticate the manifest before
// reading data members, then compare the exact file set and uncompressed bytes.
func VerifyArchive(raw []byte, key ed25519.PublicKey, issuer string) (Manifest, []byte, error) {
	var zero Manifest
	if len(raw) > MaxPackageBytes || len(key) != ed25519.PublicKeySize {
		return zero, nil, badArchive
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(z.File) > maxFiles {
		return zero, nil, badArchive
	}
	files := map[string]*zip.File{}
	names := map[string]bool{}
	total := uint64(0)
	for _, f := range z.File {
		n := f.Name
		if !f.Mode().IsRegular() || !fs.ValidPath(n) || n == "." || strings.ContainsAny(n, "\\:\x00") || n == ".." || strings.HasPrefix(n, "../") || names[strings.ToLower(n)] || f.UncompressedSize64 > MaxExpandedBytes {
			return zero, nil, badArchive
		}
		total += f.UncompressedSize64
		if total > MaxExpandedBytes {
			return zero, nil, badArchive
		}
		names[strings.ToLower(n)] = true
		files[n] = f
	}
	read := func(n string, limit int) ([]byte, error) {
		f := files[n]
		if f == nil || f.UncompressedSize64 > uint64(limit) {
			return nil, badArchive
		}
		r, e := f.Open()
		if e != nil {
			return nil, e
		}
		defer r.Close()
		b, e := io.ReadAll(io.LimitReader(r, int64(limit)+1))
		if e != nil || len(b) != int(f.UncompressedSize64) {
			return nil, badArchive
		}
		delete(files, n)
		return b, nil
	}
	manifest, e := read("manifest.json", maxManifest)
	if e != nil {
		return zero, nil, badArchive
	}
	sig, e := read("manifest.sig", ed25519.SignatureSize)
	if e != nil || !ed25519.Verify(key, manifest, sig) {
		return zero, nil, badArchive
	}
	var m Manifest
	if strictObject(manifest, &m) != nil || m.Schema != 2 || m.Type != "blustone-export+zip" || m.Algorithm != "Ed25519" || m.KeyID != KeyID(key) || m.Issuer == "" || m.ExportID == "" || m.Created.IsZero() || m.Generated.IsZero() || issuer != "" && issuer != m.Issuer || len(files) != len(m.Files) || files["Index.html"] == nil || files["Platform/Account.json"] == nil || files["README.txt"] == nil {
		return zero, nil, badArchive
	}
	for _, item := range m.Files {
		b, e := read(item.Path, MaxExpandedBytes)
		if e != nil || entry(item.Path, b) != item {
			return zero, nil, badArchive
		}
	}
	return m, manifest, nil
}
