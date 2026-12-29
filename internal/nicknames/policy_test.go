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
	for _, name := range []string{"LANTERN", "Cafe\u0301"} {
		for _, approved := range []bool{false, true} {
			if _, e := p.Check(name, approved); !errors.Is(e, ErrReserved) {
				t.Fatal(name, e)
			}
		}
	}
	if _, e := p.Check("LanternFox", false); e != nil {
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
	for _, name := range []string{"Natara", "NATARA"} {
		for _, approved := range []bool{false, true} {
			if _, e := p.Check(name, approved); !errors.Is(e, ErrReserved) {
				t.Fatal(name, approved, e)
			}
		}
	}
}

func TestNewNicknameBounds(t *testing.T) {
	p := New(nil, nil)
	for _, approved := range []bool{true, false} {
		for _, n := range []string{"ab", "abcdefghijkl", "雪山", "雪山雪山雪山雪山雪山雪山"} {
			if got, e := p.Check(n, approved); e != nil || got != n {
				t.Fatal(n, e)
			}
		}
		for _, n := range []string{"", "雪", "abcdefghijklm", "雪山雪山雪山雪山雪山雪山雪"} {
			if _, e := p.Check(n, approved); e != ErrLength {
				t.Fatal(n, e)
			}
		}
		for _, n := range []string{" a", "ab ", "a b", "a\tb", "a\u3000b", "a\u00a0b"} {
			if _, e := p.Check(n, approved); e != ErrSpace {
				t.Fatal(n, e)
			}
		}
	}
}

func TestReservedCharactersAndReleasedAlias(t *testing.T) {
	p := Default(nil)
	p.ExtraReservedCharacters = "#★"
	for _, approved := range []bool{false, true} {
		for _, name := range []string{"[DEV]", "[dev]Aster", "[AdMiN]Fox", "[mOd]雪", "[GM]", "[gM]Fox", "nickstinger",
			"[XYZ]雪", "A[DEV]", "[Devon]", "A#B", "A★", "［GM］Nick", "﹇DEV﹈"} {
			if _, err := p.Check(name, approved); err != ErrReserved {
				t.Errorf("%q approved=%v: %v", name, approved, err)
			}
		}
		for _, name := range []string{"Stinger", "STINGER", "Fox(2)", "Fox-2"} {
			if got, err := p.Check(name, approved); err != nil || got != name {
				t.Errorf("%q approved=%v: %v", name, approved, err)
			}
		}
	}
}

func TestUnmatchedSquareBracketsAnywhere(t *testing.T) {
	p := New(nil, nil)
	// Invisible TAG LEFT/RIGHT SQUARE BRACKET are already forbidden format controls.
	for _, name := range []string{"F\U000e005box", "Fox\U000e005d"} {
		if _, err := p.Check(name, true); err != ErrInvalid {
			t.Fatalf("tag bracket in %q: %v", name, err)
		}
	}
	for _, r := range "[]［］﹇﹈⁅⁆⟦⟧〚〛⦋⦌⦍⦎⦏⦐⹕⹖⹗⹘⎡⎢⎣⎤⎥⎦⎴⎵⎶\u1ac5" {
		b := string(r)
		for _, name := range []string{b + "Fox", "F" + b + "ox", "Fox" + b} {
			for _, approved := range []bool{false, true} {
				if _, err := p.Check(name, approved); err != ErrReserved {
					t.Errorf("%q approved=%v: %v", name, approved, err)
				}
			}
		}
	}
	if Key("Ａ") == Key("A") {
		t.Fatal("bracket policy changed existing name keys")
	}
}
