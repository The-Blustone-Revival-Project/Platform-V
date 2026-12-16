// SPDX-License-Identifier: GPL-3.0-only
package nicknames

import (
	"errors"
	"testing"
)

func TestMatchingAndMandatoryReservations(t *testing.T) {
	p := New([]string{"bone", "", "STRASSE"}, []string{"Lantern", "Café"})
	for _, name := range []string{"BONE", "BoneHunter", "StraßeHero"} {
		if _, e := p.Check(name, false); !errors.Is(e, ErrBlocked) {
			t.Fatal(name, e)
		}
		if _, e := p.Check(name, true); e != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"LANTERN", " Cafe\u0301 "} {
		for _, approved := range []bool{false, true} {
			if _, e := p.Check(name, approved); !errors.Is(e, ErrReserved) {
				t.Fatal(name, e)
			}
		}
	}
	if _, e := p.Check("LanternHunter", false); e != nil {
		t.Fatal(e)
	}
	if Key(" Straße ") != Key("STRASSE") || Key("Café") != Key("Cafe\u0301") {
		t.Fatal("Unicode equivalence lost")
	}
	for _, name := range []string{"\x00bad", "a\u200bb", "\xff"} {
		if _, e := p.Check(name, true); !errors.Is(e, ErrInvalid) {
			t.Fatal(name, e)
		}
	}
}
func TestBundledLists(t *testing.T) {
	p := Default(nil)
	for _, s := range []string{"BoneHunter", "FUCKhunter"} {
		if _, e := p.Check(s, false); !errors.Is(e, ErrBlocked) {
			t.Fatal(s, e)
		}
	}
	if _, e := p.Check("BLUSTONE", true); !errors.Is(e, ErrReserved) {
		t.Fatal(e)
	}
}

func TestNataraReservedEvenWithApproval(t *testing.T) {
	p := Default(nil)
	for _, name := range []string{"Natara", "NATARA", " natara "} {
		for _, approved := range []bool{false, true} {
			if _, e := p.Check(name, approved); !errors.Is(e, ErrReserved) {
				t.Fatal(name, approved, e)
			}
		}
	}
}
