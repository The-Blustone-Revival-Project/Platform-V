// SPDX-License-Identifier: GPL-3.0-only
// Package deviceanalytics collects period-scoped device observations separately
// from accounts and publishes only fixed, thresholded aggregate breakdowns.
package deviceanalytics

import (
	"errors"
	"time"
)

type Config struct {
	Period  string
	Minimum int
}

func (c Config) Validate() error {
	switch c.Period {
	case "day", "week", "month", "quarter", "year":
	default:
		return errors.New("invalid device reporting period")
	}
	if c.Minimum < 2 || c.Minimum > 100000 {
		return errors.New("invalid device reporting minimum")
	}
	return nil
}

// Windows are UTC calendar periods, never rolling ranges or 30-day months.
func window(at time.Time, period string) (time.Time, time.Time) {
	at = at.UTC()
	y, m, d := at.Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	switch period {
	case "day":
		return start, start.AddDate(0, 0, 1)
	case "week":
		start = start.AddDate(0, 0, -(int(start.Weekday())+6)%7)
		return start, start.AddDate(0, 0, 7)
	case "month":
		start = time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 1, 0)
	case "quarter":
		start = time.Date(y, time.Month((int(m)-1)/3*3+1), 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 3, 0)
	default:
		start = time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(1, 0, 0)
	}
}
