package replays

import (
	"testing"

	replayscfg "github.com/owlcms/video/internal/config/replays"
)

func TestTokenLinksAreUsableAsCopied(t *testing.T) {
	const token, lan = "Ab-Cd_ef0123", "http://192.168.1.120:8091"

	local := tokenLinkKinds(&replayscfg.Config{})
	want := []string{token, lan + "/?token=" + token, lan + "/replay/1?token=" + token}
	if len(local) != len(want) {
		t.Fatalf("%d copy buttons without a public address, want %d", len(local), len(want))
	}
	for i, kind := range local {
		if got := kind.build(token, lan, ""); got != want[i] {
			t.Errorf("%s copies %q, want %q", kind.label, got, want[i])
		}
	}

	public := tokenLinkKinds(&replayscfg.Config{PublicURL: "https://a.replays.example.org"})
	if len(public) != 4 {
		t.Fatalf("%d copy buttons with a public address, want 4", len(public))
	}
	if got := public[3].build(token, lan, "https://a.replays.example.org"); got != "https://a.replays.example.org/?token="+token {
		t.Errorf("public sign-in copies %q", got)
	}
}

// Each token row also copies the address of every camera served to browsers.
func TestTokenRowsCopyTheCameraAddresses(t *testing.T) {
	previous := cameraShortIDs
	t.Cleanup(func() { cameraShortIDs = previous })
	SetCameraLinks(func() []string { return []string{"C1", "R 2"} })

	const token, lan = "Ab-Cd_ef0123", "http://192.168.1.120:8091"
	kinds := tokenLinkKinds(&replayscfg.Config{})
	if len(kinds) != 5 {
		t.Fatalf("%d copy buttons with two cameras, want 5", len(kinds))
	}
	for i, want := range []string{lan + "/camera/C1?token=" + token, lan + "/camera/R%202?token=" + token} {
		kind := kinds[3+i]
		if got := kind.build(token, lan, ""); got != want {
			t.Errorf("%s copies %q, want %q", kind.label, got, want)
		}
	}
	if kinds[3].label != "C1" || kinds[4].label != "R 2" {
		t.Errorf("camera buttons are labelled %q and %q", kinds[3].label, kinds[4].label)
	}
}
