// SPDX-License-Identifier: GPL-3.0-only
package region

import (
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"time"

	mmdb "github.com/oschwald/maxminddb-golang/v2"
)

// Geo owns a read-only mapping. Operators atomically replace the file in
// a mounted directory. Open a replacement before retiring the previous
// mapping, and never log individual lookup inputs or decoder errors.
type Geo struct {
	mu     sync.RWMutex
	reader *mmdb.Reader
	stop   chan struct{}
	done   chan struct{}
}

func OpenGeo(path string, log *slog.Logger) *Geo {
	g := &Geo{stop: make(chan struct{}), done: make(chan struct{})}
	g.reload(path, log)
	go func() {
		defer close(g.done)
		tick := time.NewTicker(time.Hour)
		defer tick.Stop()
		for {
			select {
			case <-g.stop:
				return
			case <-tick.C:
				g.reload(path, log)
			}
		}
	}()
	return g
}

func (g *Geo) reload(path string, log *slog.Logger) {
	db, err := mmdb.Open(path)
	if err != nil || (db.Metadata.DatabaseType != "GeoLite2-City" && db.Metadata.DatabaseType != "GeoIP2-City") {
		if db != nil {
			db.Close()
		}
		log.Warn("geoip_city_unavailable")
		return
	}
	g.mu.Lock()
	old := g.reader
	g.reader = db
	g.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

func (g *Geo) Close() {
	close(g.stop)
	<-g.done
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reader != nil {
		g.reader.Close()
		g.reader = nil
	}
}

func (g *Geo) Estimate(ip netip.Addr) string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if g.reader == nil {
		return ""
	}
	var result struct {
		Location struct {
			Zone string `maxminddb:"time_zone"`
		} `maxminddb:"location"`
	}
	hit := g.reader.Lookup(ip)
	if !hit.Found() || hit.Decode(&result) != nil {
		return ""
	}
	return strings.Clone(result.Location.Zone)
}
