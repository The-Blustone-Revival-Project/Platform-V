// SPDX-License-Identifier: GPL-3.0-only
package deviceanalytics

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// Reporter opens only the released database, in SQLite read-only mode. Deploy it
// without collection/key volumes. It accepts no filters, queries or raw-data API.
type Reporter struct{ db *sql.DB }

func OpenReporter(path string) (*Reporter, error) {
	absolute, e := filepath.Abs(path)
	if e != nil {
		return nil, e
	}
	p := filepath.ToSlash(absolute)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: "mode=ro"}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	if _, e = db.Exec("PRAGMA busy_timeout=1000"); e != nil {
		db.Close()
		return nil, e
	}
	return &Reporter{db}, nil
}
func (r *Reporter) Close() error { return r.db.Close() }
func (r *Reporter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if req.URL.Path != "/reports" {
		http.NotFound(w, req)
		return
	}
	if req.Method != "GET" {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(405)
		return
	}
	if req.URL.RawQuery != "" {
		w.WriteHeader(400)
		return
	}
	rows, e := r.db.QueryContext(req.Context(), "SELECT payload FROM (SELECT start,payload FROM reports ORDER BY start DESC LIMIT 240) ORDER BY start")
	if e != nil {
		w.WriteHeader(503)
		return
	}
	defer rows.Close()
	result := []Row{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			break
		}
		var part []Row
		if e = json.Unmarshal(b, &part); e != nil {
			break
		}
		result = append(result, part...)
	}
	if e == nil {
		e = rows.Err()
	}
	if e != nil {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
