// SPDX-License-Identifier: GPL-3.0-only
package region

import (
	"testing"
	"time"
)

func TestAutomaticRefreshAfterTransition(t *testing.T) {
	before := time.Date(2027, 3, 13, 22, 0, 0, 0, time.UTC)
	spring := time.Date(2027, 3, 14, 7, 0, 0, 0, time.UTC)
	fall := time.Date(2027, 11, 7, 6, 0, 0, 0, time.UTC)
	p := Profile{Mode: "automatic"}
	p.Estimate("America/New_York", before)
	p.Started = true
	if p.Active.Offset.V != -300 || p.Active.ChangeAt != spring.Unix() || p.Active.After != -240 {
		t.Fatal(p)
	}
	if p.Clock(spring.Add(-time.Second)).Offset != -18000 || p.Clock(spring).Offset != -14400 {
		t.Fatal("missed transition with no login")
	}
	p.advance(spring)
	if p.Active != fixed(-240) {
		t.Fatal(p)
	}
	p.Estimate("America/New_York", spring)
	if p.Effective != 0 || p.Active.ChangeAt != fall.Unix() || p.Active.After != -300 {
		t.Fatal("expected next autumn transition", p)
	}
	p.Estimate("America/Puerto_Rico", spring)
	if p.Active != fixed(-240) {
		t.Fatal("identical offsets may have different future rules", p)
	}
}

func TestManualAfterAutomaticTransition(t *testing.T) {
	now := time.Date(2027, 3, 14, 6, 0, 0, 0, time.UTC)
	p := Profile{Mode: "automatic"}
	p.Estimate("America/New_York", now)
	p.Started = true
	p.Manual(-300, now)
	midnight := time.Date(2027, 3, 15, 4, 0, 0, 0, time.UTC)
	if p.Effective != midnight.Unix() || p.Pending != fixed(-300) {
		t.Fatal(p)
	}
	if p.Clock(now.Add(time.Hour)).Offset != -14400 {
		t.Fatal("current day lost its transition")
	}
	p.advance(midnight)
	p.Estimate("Asia/Tokyo", midnight)
	if p.Active != fixed(-300) || p.Pending.Offset.Valid || p.Mode != "manual" {
		t.Fatal("manual selection did not stay fixed", p)
	}
	p.Automatic(midnight)
	if p.Active != fixed(-300) || p.Mode != "automatic" {
		t.Fatal("automatic without an estimate lost current offset")
	}
}

func TestDestinationChangesBeforeActivation(t *testing.T) {
	now := time.Date(2027, 3, 14, 6, 0, 0, 0, time.UTC)
	p := Profile{Mode: "automatic", Started: true, Active: fixed(-480)}
	p.Estimate("America/New_York", now)
	if p.Pending.Offset.V != -240 || p.Effective != now.Add(2*time.Hour).Unix() || p.Pending.After != -300 {
		t.Fatal("pending estimate should describe the destination at activation", p)
	}
	p.advance(now.Add(2 * time.Hour))
	if p.Active.Offset.V != -240 || p.Pending.Offset.Valid {
		t.Fatal(p)
	}
}

func TestHalfHourSeasonalTransition(t *testing.T) {
	p := Profile{Mode: "automatic"}
	p.Estimate("Australia/Lord_Howe", time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	if p.Active.Offset.V != 660 || p.Active.After != 630 || p.Active.ChangeAt == 0 {
		t.Fatal(p)
	}
	if p.Clock(time.Unix(p.Active.ChangeAt, 0)).Offset != 630*60 {
		t.Fatal("wrong non-hour transition")
	}
}

func TestMidnightGap(t *testing.T) {
	at := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	p := Profile{Mode: "automatic", Active: fixed(0), Started: true}
	p.Active.ChangeAt, p.Active.After = at.Unix(), 60
	p.Manual(345, at.Add(-time.Minute))
	if p.Effective != at.Unix() {
		t.Fatal("skipped midnight must start at transition", p)
	}
}
