package httpServer

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/owlcms/video/internal/config"
	"github.com/owlcms/video/internal/config/replays"
	"github.com/owlcms/video/internal/state"
)

const (
	kateReplay = "2026-12-26_10h00m00s_SMITH,_Katherine_SNATCH_attempt1_Camera1.mp4"
	annReplay  = "2026-12-26_10h01m00s_SMITH,_Kath_SNATCH_attempt1_Camera1.mp4"
)

func TestDisplayNameOfReplays(t *testing.T) {
	videoDir := withReplayTestVideoDir(t)
	writeReplayTestFile(t, videoDir, "3", kateReplay)
	writeReplayTestFile(t, videoDir, "3", annReplay)
	if err := RememberDisplayName("3", "SMITH, Katherine", "SMITH, Kate"); err != nil {
		t.Fatal(err)
	}

	lifts, err := buildGroupedReplayLifts("3")
	if err != nil {
		t.Fatal(err)
	}
	// Kate is before Kath, Katherine is after
	sortReplayLifts(lifts, "athlete")
	if len(lifts) != 2 || lifts[0].Athlete != "SMITH, Katherine" || lifts[0].DisplayName != "SMITH, Kate" {
		t.Fatalf("unexpected lifts %+v", lifts)
	}
	if lifts[1].Athlete != "SMITH, Kath" || lifts[1].DisplayName != "SMITH, Kath" {
		t.Fatalf("expected the registration name, got %+v", lifts[1])
	}

	if err := PublishReplayState(1, "3", kateReplay, 0); err != nil {
		t.Fatal(err)
	}
	published, err := findPublishedReplayForCamera(1)
	if err != nil {
		t.Fatal(err)
	}
	if published.AthleteName != "SMITH, Katherine" || published.DisplayName != "SMITH, Kate" || published.Filename != kateReplay {
		t.Fatalf("unexpected published replay %+v", published)
	}

	// the page also shows the configured platform
	oldInstallDir := config.InstallDir
	config.InstallDir = t.TempDir()
	t.Cleanup(func() { config.InstallDir = oldInstallDir })
	configFile := filepath.Join(config.InstallDir, "config.toml")
	if err := os.WriteFile(configFile, []byte("videoDir = '"+videoDir+"'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := replays.LoadConfig(configFile); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	listVideos := httptest.NewRequest(http.MethodGet, "/?session=3", nil)
	listFilesHandler(recorder, listVideos)
	page := recorder.Body.String()
	if !strings.Contains(page, "SMITH, Kate - SNATCH") || strings.Contains(page, "SMITH, Katherine - SNATCH") {
		t.Fatalf("the page does not show the display name: %s", page)
	}
}

func TestRememberDisplayNameChanges(t *testing.T) {
	videoDir := withReplayTestVideoDir(t)
	writeReplayTestFile(t, videoDir, "3", kateReplay)
	namesFile := filepath.Join(videoDir, "3", displayNamesFile)

	// nothing to remember when both names are the same
	if err := RememberDisplayName("3", "SMITH, Katherine", "SMITH, Katherine"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(namesFile); !os.IsNotExist(err) {
		t.Fatalf("unexpected %s: %v", displayNamesFile, err)
	}

	for _, name := range []string{"SMITH, Kate", "SMITH, Kat", "SMITH, Katherine"} {
		if err := RememberDisplayName("3", "SMITH, Katherine", name); err != nil {
			t.Fatal(err)
		}
		if shown := loadDisplayNames("3").displayName("SMITH, Katherine"); shown != name {
			t.Fatalf("expected %q, got %q", name, shown)
		}
	}

	// a damaged file does not hide the replays
	if err := os.WriteFile(namesFile, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if shown := loadDisplayNames("3").displayName("SMITH, Katherine"); shown != "SMITH, Katherine" {
		t.Fatalf("unexpected name %q", shown)
	}
}

func TestStatusMessageNames(t *testing.T) {
	oldAthlete, oldDisplayName := state.CurrentAthlete, state.CurrentDisplayName
	t.Cleanup(func() { state.CurrentAthlete, state.CurrentDisplayName = oldAthlete, oldDisplayName })
	state.CurrentAthlete = "SMITH, Katherine"
	state.CurrentDisplayName = "SMITH, Kate"

	current := buildStatusMessage(Ready, "")
	if current.AthleteName != "SMITH, Katherine" || current.DisplayName != "SMITH, Kate" {
		t.Fatalf("unexpected names %+v", current)
	}
	// another athlete must not get the display name of the current one
	other := buildStatusMessageWithDetails(Ready, "", StatusAttemptDetails{AthleteName: "DOE, Ann"})
	if other.AthleteName != "DOE, Ann" || other.DisplayName != "DOE, Ann" {
		t.Fatalf("unexpected names %+v", other)
	}
}
