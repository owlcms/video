package httpServer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/owlcms/video/internal/config"
	"github.com/owlcms/video/internal/logging"
)

// displayNamesFile is kept in each session directory. The replay files are named
// after the registration name; this file gives the name to show instead, for the
// athletes who have another one.
const displayNamesFile = "display_names.json"

// displayNames maps the athlete name found in the replay file names to the name to show.
type displayNames map[string]string

var displayNamesMu sync.Mutex

// displayName returns the name to show, which is the registration name unless
// another one was received.
func (names displayNames) displayName(athlete string) string {
	if name := names[athlete]; name != "" {
		return name
	}
	return athlete
}

func displayNamesPath(session string) string {
	return filepath.Join(config.GetVideoDir(), session, displayNamesFile)
}

func readDisplayNames(session string) (displayNames, error) {
	names := make(displayNames)
	content, err := os.ReadFile(displayNamesPath(session))
	if os.IsNotExist(err) {
		return names, nil
	}
	if err != nil {
		return names, err
	}
	if err := json.Unmarshal(content, &names); err != nil {
		return make(displayNames), fmt.Errorf("invalid %s: %w", displayNamesPath(session), err)
	}
	return names, nil
}

// loadDisplayNames returns the names to show for a session. Replays remain
// available under the registration names if they cannot be read.
func loadDisplayNames(session string) displayNames {
	displayNamesMu.Lock()
	defer displayNamesMu.Unlock()
	names, err := readDisplayNames(session)
	if err != nil {
		logging.WarningLogger.Printf("Failed to read display names: %v", err)
	}
	return names
}

// RememberDisplayName records the name to show for the replays of an athlete.
// The session directory must exist.
func RememberDisplayName(session string, athlete string, displayName string) error {
	cleanSession, err := sanitizeReplaySessionID(session)
	if err != nil {
		return fmt.Errorf("invalid replay session %q: %w", session, err)
	}
	// same as when reading the name back from the file name
	athlete = strings.ReplaceAll(athlete, "_", " ")
	if displayName == "" {
		displayName = athlete
	}

	displayNamesMu.Lock()
	defer displayNamesMu.Unlock()
	names, err := readDisplayNames(cleanSession)
	if err != nil {
		logging.WarningLogger.Printf("Replacing unreadable display names: %v", err)
	}
	if names.displayName(athlete) == displayName {
		return nil
	}
	if displayName == athlete {
		delete(names, athlete)
	} else {
		names[athlete] = displayName
	}

	content, err := json.MarshalIndent(names, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(displayNamesPath(cleanSession), content, 0o644)
}
