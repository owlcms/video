package cameras

import (
	"strings"
	"testing"
)

func TestDetectShortIDConflictsIgnoresCase(t *testing.T) {
	conflicts := detectShortIDConflicts([]sourceSpec{
		{Name: "Left", ShortID: "C1"}, {Name: "Right", ShortID: "c1"}, {Name: "Back", ShortID: "C2"}, {Name: "None"},
	})
	if len(conflicts) != 1 || !strings.Contains(conflicts[0], "Left") || !strings.Contains(conflicts[0], "Right") {
		t.Fatalf("conflicts = %q", conflicts)
	}
}

func TestCheckEditedShortID(t *testing.T) {
	for _, c := range []struct {
		entered, stored string
		ok              bool
	}{
		{"C1", "", true},
		{"Left-2_a", "C1", true},
		{"", "C1", true},
		{"C 1", "C 1", true}, // an existing ID is reported, not rewritten
		{"C 1", "C1", false},
		{"a/b", "", false},
		{"é", "", false},
	} {
		if err := checkEditedShortID(c.entered, c.stored); (err == nil) != c.ok {
			t.Errorf("checkEditedShortID(%q, %q) = %v, want ok=%t", c.entered, c.stored, err, c.ok)
		}
	}
}

func TestDuplicateShortIDOwner(t *testing.T) {
	usb := []sourceSpec{{SourceType: "usb", Key: "u1", Name: "Left", ShortID: "C1"}, {SourceType: "usb", Key: "u2", Name: "Right", ShortID: "C2"}}
	rtsp := []sourceSpec{{SourceType: "rtsp", Key: "u1", Name: "Door", ShortID: "R1"}}

	if owner, found := duplicateShortIDOwner("c2", "usb", "u1", usb, rtsp); !found || owner != "Right" {
		t.Fatalf("a short ID used by another camera = %q, %t; want Right, true (case-insensitive)", owner, found)
	}
	if _, found := duplicateShortIDOwner("C1", "usb", "u1", usb, rtsp); found {
		t.Fatal("a camera conflicts with its own short ID")
	}
	// Same key in another kind of source is another camera.
	if owner, found := duplicateShortIDOwner("R1", "usb", "u1", usb, rtsp); !found || owner != "Door" {
		t.Fatalf("short ID of an RTSP source with the same key = %q, %t; want Door, true", owner, found)
	}
	if _, found := duplicateShortIDOwner("", "usb", "u1", usb, rtsp); found {
		t.Fatal("a blank short ID conflicts")
	}
	if _, found := duplicateShortIDOwner("NEW", "usb", "u1", usb, rtsp); found {
		t.Fatal("a new short ID conflicts")
	}
}

func TestClaimShortIDRefusesRepeatsInOneSave(t *testing.T) {
	owners := map[string]string{}
	for _, claim := range []struct {
		id, name string
		ok       bool
	}{
		{"C1", "Left", true}, {"", "NoID", true}, {"", "AlsoNoID", true}, {"C2", "Right", true}, {"c1", "Back", false},
	} {
		if err := claimShortID(owners, claim.id, claim.name); (err == nil) != claim.ok {
			t.Fatalf("claimShortID(%q, %q) = %v, want ok=%t", claim.id, claim.name, err, claim.ok)
		}
	}
}
