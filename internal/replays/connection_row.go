package replays

import (
	"slices"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	replayscfg "github.com/owlcms/video/internal/config/replays"
	"github.com/owlcms/video/internal/i18n"
	"github.com/owlcms/video/internal/logging"
	"github.com/owlcms/video/internal/monitor"
)

var (
	connectionSyncDone = make(chan struct{})
	connectionSyncStop sync.Once
)

// commitEntry is an entry whose value is applied on Enter or when it loses focus.
type commitEntry struct {
	widget.Entry
	commit func(string)
}

func newCommitEntry(commit func(string)) *commitEntry {
	entry := &commitEntry{commit: commit}
	entry.ExtendBaseWidget(entry)
	entry.OnSubmitted = commit
	return entry
}

func (e *commitEntry) FocusLost() {
	e.Entry.FocusLost()
	e.commit(e.Text)
}

// applyServerAddress saves a new owlcms server address and reconnects to it.
func applyServerAddress(cfg *replayscfg.Config, window fyne.Window, address string) bool {
	cfg.OwlCMS = address
	if err := replayscfg.UpdateConfigFile(moduleConfigPath, address); err != nil {
		logging.ErrorLogger.Printf("Error updating config file: %v", err)
		dialog.ShowError(err, window)
		return false
	}
	go monitor.Reconnect(cfg)
	return true
}

// applyPlatform saves the platform to follow and reconnects for it.
func applyPlatform(cfg *replayscfg.Config, window fyne.Window, platform string) bool {
	cfg.Platform = platform
	if err := replayscfg.UpdatePlatform(moduleConfigPath, platform); err != nil {
		logging.ErrorLogger.Printf("Error updating platform: %v", err)
		dialog.ShowError(err, window)
		return false
	}
	go monitor.Reconnect(cfg)
	updateTitle()
	return true
}

// platformOptions lists the platforms to offer. The configured platform is kept
// in the list when the server has not provided it, so that it remains visible.
func platformOptions(known []string, current string) []string {
	options := slices.Clone(known)
	if current != "" && !slices.Contains(options, current) {
		options = append(options, current)
	}
	return options
}

// newConnectionRow shows the owlcms server address and the platform, and allows
// changing them. Both can also change without the user (server discovery,
// platform list received from owlcms), so the widgets follow the configuration.
func newConnectionRow(cfg *replayscfg.Config, window fyne.Window) fyne.CanvasObject {
	var shownAddress, shownPlatform string
	var address *commitEntry
	address = newCommitEntry(func(text string) {
		value := strings.TrimSpace(text)
		if value == "" || value == cfg.OwlCMS {
			address.SetText(cfg.OwlCMS)
			return
		}
		applyServerAddress(cfg, window, value)
	})
	address.SetPlaceHolder(i18n.T("Server.NotLocatedShort"))

	platform := widget.NewSelect(nil, func(selected string) {
		if selected != "" && selected != cfg.Platform {
			applyPlatform(cfg, window, selected)
		}
	})
	platform.PlaceHolder = i18n.T("Platform.NoneShort")

	refresh := func() {
		if cfg.OwlCMS != shownAddress {
			shownAddress = cfg.OwlCMS
			address.SetText(shownAddress)
		}
		options := platformOptions(monitor.GetStoredPlatforms(), cfg.Platform)
		if !slices.Equal(options, platform.Options) {
			platform.SetOptions(options)
		}
		if cfg.Platform != shownPlatform {
			shownPlatform = cfg.Platform
			if shownPlatform == "" {
				platform.ClearSelected()
			} else {
				platform.SetSelected(shownPlatform)
			}
			updateTitle()
		}
	}
	refresh()

	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-connectionSyncDone:
				return
			case <-ticker.C:
				fyne.Do(refresh)
			}
		}
	}()

	return container.NewHBox(
		widget.NewLabel(i18n.T("Server.Label")),
		container.NewGridWrap(fyne.NewSize(180, address.MinSize().Height), address),
		widget.NewLabel(i18n.T("Platform.Label")),
		platform,
	)
}

// stopConnectionSync stops following the configuration when Video shuts down.
func stopConnectionSync() {
	connectionSyncStop.Do(func() { close(connectionSyncDone) })
}
