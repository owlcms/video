package replays

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/owlcms/video/internal/access"
	"github.com/owlcms/video/internal/config"
	"github.com/owlcms/video/internal/config/cameras"
	replayscfg "github.com/owlcms/video/internal/config/replays"
	"github.com/owlcms/video/internal/httpServer"
	"github.com/owlcms/video/internal/i18n"
	"github.com/owlcms/video/internal/iputils"
	"github.com/owlcms/video/internal/logging"
	"github.com/owlcms/video/internal/monitor"
	"github.com/owlcms/video/internal/opendir"
	"github.com/owlcms/video/internal/recording"
)

var (
	titleLabel             *widget.Label
	camerasAvailable       bool
	localCamerasConfigPath string

	// moduleConfig is the loaded replays configuration; moduleConfigPath is the
	// file every in-app edit is written back to.
	moduleConfig      *replayscfg.Config
	moduleConfigPath  string
	startupScanMu     sync.Mutex
	startupScanCancel context.CancelFunc
	terminated        bool
	viewerAccess      *access.Service
)

// beginStartupScan cancels any in-flight scan and returns the context for a new
// one. It reports false once the module has been shut down for good.
func beginStartupScan() (context.Context, bool) {
	startupScanMu.Lock()
	defer startupScanMu.Unlock()
	if terminated {
		return nil, false
	}
	if startupScanCancel != nil {
		startupScanCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	startupScanCancel = cancel
	return ctx, true
}

// stopServices tears down the Replays services. When terminal is true the
// module is stopped for good and cannot be restarted.
func stopServices(terminal bool) {
	startupScanMu.Lock()
	if terminal {
		terminated = true
	}
	if startupScanCancel != nil {
		startupScanCancel()
		startupScanCancel = nil
	}
	startupScanMu.Unlock()

	recording.TerminateRecordings()
	monitor.DisconnectMQTT()
}

// Shutdown stops all Replays services permanently; the module cannot be
// restarted afterwards.
func Shutdown() {
	stopConnectionSync()
	logging.InfoLogger.Println("Shutting down replays module...")
	stopServices(true)
	logging.InfoLogger.Println("Replays module shutdown complete")
}

// showOwlCMSServerAddress shows a dialog with the OwlCMS server address
func showOwlCMSServerAddress(cfg *replayscfg.Config, window fyne.Window) {
	var message string
	if cfg.OwlCMS == "" {
		message = i18n.T("Server.NotLocated")
	} else {
		message = i18n.T("Server.Current", cfg.OwlCMS)
	}

	entry := widget.NewEntry()
	entry.SetPlaceHolder(i18n.T("Server.EnterNew"))

	updateFunc := func() {
		newAddress := entry.Text
		if newAddress != "" {
			if !applyServerAddress(cfg, window, newAddress) {
				return
			}
			dialog.ShowInformation(i18n.T("Common.Success"), i18n.T("Server.Updated"), window)
		}
	}

	// Set the entry's OnSubmitted handler
	entry.OnSubmitted = func(string) { updateFunc() }

	form := container.NewBorder(
		nil,
		nil,
		nil,
		widget.NewButton(i18n.T("Common.Update"), updateFunc),
		entry,
	)

	content := container.NewVBox(
		widget.NewLabel(message),
		form,
	)
	dialog := dialog.NewCustom(i18n.T("Server.Address"), i18n.T("Common.Close"), content, window)
	dialog.Resize(fyne.NewSize(400, 0))
	dialog.Show()
}

func showRemoteCamerasImportDialog(cfg *replayscfg.Config, window fyne.Window) {
	serverAddress := widget.NewEntry()
	serverAddress.SetPlaceHolder(fmt.Sprintf("192.168.1.10:%d", defaultVideoHTTPPort))
	content := container.NewVBox(
		widget.NewLabel(i18n.T("Import.Address")),
		serverAddress,
		widget.NewLabel(i18n.T("Import.Port", defaultVideoHTTPPort)),
	)

	dialog.NewCustomConfirm(i18n.T("Import.Title"), i18n.T("Import.Fetch"), i18n.T("Common.Cancel"), content,
		func(use bool) {
			if !use {
				return
			}

			address := serverAddress.Text
			go func() {
				preview, err := loadRemoteCamerasImportPreview(address)
				if err == nil && len(preview.OrderedStreams) == 0 {
					err = i18n.Error("Import.NoStreams")
				}
				if err == nil && !preview.CompatibilityAllowed {
					err = errors.New(preview.CompatibilityMessage)
				}

				fyne.Do(func() {
					if err != nil {
						dialog.ShowError(i18n.Localized(err), window)
						return
					}
					showCameraSelectionDialog(cfg, preview, address, window)
				})
			}()
		}, window).Show()
}

func showSelectCamerasDialog(cfg *replayscfg.Config, window fyne.Window) {
	go func() {
		var (
			preview      *localCamerasImportPreview
			sourceServer string
			err          error
		)
		if camerasAvailable {
			preview, err = loadLocalCamerasImportPreview(localCamerasConfigPath)
		} else {
			sourceServer = strings.TrimSpace(cfg.CamerasServer)
			if sourceServer == "" {
				fyne.Do(func() {
					showRemoteCamerasImportDialog(cfg, window)
				})
				return
			}
			preview, err = loadRemoteCamerasImportPreview(sourceServer)
		}

		fyne.Do(func() {
			if err != nil {
				dialog.ShowError(i18n.Localized(err), window)
				return
			}
			if len(preview.OrderedStreams) == 0 {
				dialog.ShowInformation(i18n.T("Select.Title"), i18n.T("Import.NoStreams"), window)
				return
			}
			if sourceServer != "" && !preview.CompatibilityAllowed {
				dialog.ShowError(errors.New(preview.CompatibilityMessage), window)
				return
			}
			showCameraSelectionDialog(cfg, preview, sourceServer, window)
		})
	}()
}

func showCameraSelectionDialog(cfg *replayscfg.Config, preview *localCamerasImportPreview, sourceServer string, window fyne.Window) {
	selected, available := selectedCamerasFirst(preview, cfg.Multicast)
	optionByLabel := make(map[string]localCamerasStream, len(preview.OrderedStreams))
	formatOption := func(stream localCamerasStream) string {
		return i18n.T("Select.Option", formatPreviewShortID(stream.ShortID), stream.Name, stream.Kind, stream.OutputPort)
	}
	options := make([]string, 0, len(preview.OrderedStreams))
	for _, stream := range append(append([]localCamerasStream{}, selected...), available...) {
		label := formatOption(stream)
		optionByLabel[label] = stream
		options = append(options, label)
	}

	selectors := make([]*widget.Select, maxImportedCameraStreams)
	formItems := make([]*widget.FormItem, 0, maxImportedCameraStreams)
	for index := range selectors {
		selector := widget.NewSelect(options, nil)
		selector.PlaceHolder = i18n.T("Select.NotSelected")
		if index < len(selected) {
			selector.SetSelected(formatOption(selected[index]))
		}
		selectors[index] = selector
		selectorContainer := container.NewGridWrap(fyne.NewSize(360, selector.MinSize().Height), selector)
		clearButton := widget.NewButtonWithIcon("", theme.ContentClearIcon(), selector.ClearSelected)
		formItems = append(formItems, widget.NewFormItem(i18n.T("Common.Camera", index+1), container.NewBorder(nil, nil, nil, clearButton, selectorContainer)))
	}

	content := container.NewVBox(
		widget.NewLabel(i18n.T("Select.Order")),
		widget.NewForm(formItems...),
	)

	dialog.NewCustomConfirm(i18n.T("Select.Title"), i18n.T("Common.Save"), i18n.T("Common.Cancel"), content, func(save bool) {
		if !save {
			return
		}
		newSelection := make([]localCamerasStream, 0, maxImportedCameraStreams)
		selectedPorts := make(map[int]struct{}, maxImportedCameraStreams)
		for _, selector := range selectors {
			if selector.Selected == "" {
				continue
			}
			stream := optionByLabel[selector.Selected]
			if _, duplicate := selectedPorts[stream.OutputPort]; duplicate {
				dialog.ShowError(errors.New(i18n.T("Select.Once")), window)
				return
			}
			selectedPorts[stream.OutputPort] = struct{}{}
			newSelection = append(newSelection, stream)
		}
		if len(newSelection) == 0 {
			dialog.ShowError(errors.New(i18n.T("Select.AtLeastOne")), window)
			return
		}
		if err := applyLocalCamerasImport(cfg, preview, newSelection, moduleConfigPath); err != nil {
			dialog.ShowError(errors.New(i18n.T("Common.SaveFailed", err)), window)
			return
		}
		if sourceServer != "" {
			if err := replayscfg.UpdateCamerasServer(moduleConfigPath, sourceServer); err != nil {
				dialog.ShowError(errors.New(i18n.T("Common.SaveFailed", err)), window)
				return
			}
			cfg.CamerasServer = sourceServer
		}
		cfg.Cameras = cfg.Multicast.BuildCameraConfigs()
		config.SetCameraConfigs(cfg.Cameras)
		if err := recording.EnsureCompatibleFFmpegForRecording(cfg.Cameras); err != nil {
			logging.WarningLogger.Printf("Warning: failed to switch to compatible ffmpeg for recording: %v", err)
		}
		dialog.ShowInformation(i18n.T("Common.Success"), i18n.T("Select.Saved"), window)
	}, window).Show()
}

// showPlatformSelection shows a dialog with platform selection dropdown
func showPlatformSelection(cfg *replayscfg.Config, window fyne.Window) {
	// Use the stored validated platforms if available
	platforms := monitor.GetStoredPlatforms()

	// If no platforms are stored, try to request them
	if len(platforms) == 0 {
		// Check if we have a server connection before trying to request platforms
		if cfg.OwlCMS == "" {
			dialog.ShowInformation(i18n.T("Platform.Title"), i18n.T("Platform.NoServer"), window)
			return
		}

		// Request fresh platform list
		monitor.PublishConfig(cfg.Platform)

		// Wait up to 2 seconds for response
		select {
		case platforms = <-monitor.PlatformListChan:
			// got platforms
		case <-time.After(2 * time.Second):
			dialog.ShowInformation(i18n.T("Platform.Title"), i18n.T("Platform.NoResponse"), window)
			return
		}
	}

	if len(platforms) == 0 {
		dialog.ShowInformation(i18n.T("Platform.Title"), i18n.T("Platform.NoneConfigured"), window)
		return
	}

	combo := widget.NewSelect(platforms, nil)
	// Only set the current platform if it exists in the list
	for _, p := range platforms {
		if p == cfg.Platform {
			combo.SetSelected(cfg.Platform)
			break
		}
	}

	content := container.NewVBox(
		widget.NewLabel(i18n.T("Platform.Label")),
		combo,
	)

	dialog := dialog.NewCustomConfirm(i18n.T("Platform.Title"), i18n.T("Common.Update"), i18n.T("Common.Cancel"), content,
		func(update bool) {
			if update && combo.Selected != "" {
				if !applyPlatform(cfg, window, combo.Selected) {
					return
				}
				dialog.ShowInformation(i18n.T("Common.Success"), i18n.T("Platform.Updated"), window)
			}
		}, window)
	dialog.Resize(fyne.NewSize(300, 0))
	dialog.Show()
}

func updateTitle() {
	platform := replayscfg.GetCurrentConfig().Platform
	if platform == "" {
		titleLabel.SetText(i18n.T("Replays.TitleNoPlatform"))
		return
	}
	titleLabel.SetText(i18n.T("Replays.TitlePlatform", platform))
}

// isUnicastIP reports whether ip is a unicast listen address (0.0.0.0 or a
// non-multicast IP), as opposed to a multicast group address.
func isUnicastIP(ip string) bool {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	return !parsed.IsMulticast()
}

func localMulticastMismatchNote(cfg *replayscfg.Config) string {
	replaysIP := strings.TrimSpace(cfg.Multicast.IP)

	// If replays is configured for unicast listening, show an informational note
	if isUnicastIP(replaysIP) {
		logging.InfoLogger.Printf("Replays is in unicast mode (listening on %s)", replaysIP)
		return i18n.T("Startup.Unicast", replaysIP, cameras.PreviewLoopbackAddress)
	}

	camerasCfg, camerasConfigPath, err := loadStartupCamerasConfigForComparison()
	if err != nil {
		logging.WarningLogger.Printf("Skipping cameras/replays multicast check: %v", err)
		return ""
	}

	if camerasConfigPath == "" {
		return ""
	}

	camerasIP := strings.TrimSpace(camerasCfg.Multicast.IP)
	if replaysIP == "" || camerasIP == "" || replaysIP == camerasIP {
		return ""
	}

	logging.WarningLogger.Printf("Replays multicast IP (%s) differs from Cameras multicast IP (%s)", replaysIP, camerasIP)
	return i18n.T("Startup.MulticastDiffers", camerasIP, replaysIP)
}

func loadStartupCamerasConfigForComparison() (*cameras.Config, string, error) {
	configPath := config.CamerasConfigPath()
	cfg, err := cameras.LoadConfigFromFile(configPath)
	if err != nil {
		return nil, "", err
	}
	return cfg, configPath, nil
}

// Options carries the host-supplied startup settings for the Replays module.
type Options struct {
	ConfigPath        string
	CamerasConfigPath string
	CamerasAvailable  bool
	Enabled           bool
	Access            *access.Service
}

// UI exposes the Replays module content, menus and lifecycle hooks to the host.
type UI struct {
	Content             fyne.CanvasObject
	Menus               []*fyne.Menu
	Start               func(camerasStartupComplete <-chan struct{})
	SetCamerasAvailable func(bool)
	// ShowAccessTokens opens the access token dialog.
	ShowAccessTokens func()

	window fyne.Window
	cfg    *replayscfg.Config
}

// Init loads the Replays module configuration and prepares the recording runtime.
// It must be called before BuildUI.
func Init(opts Options) error {
	moduleConfigPath = opts.ConfigPath
	camerasAvailable = opts.CamerasAvailable
	localCamerasConfigPath = opts.CamerasConfigPath
	viewerAccess = opts.Access

	cfg, err := replayscfg.LoadConfig(opts.ConfigPath)
	if err != nil {
		return fmt.Errorf("loading replays config %s: %w", opts.ConfigPath, err)
	}
	if opts.Enabled && opts.CamerasAvailable {
		if err := syncLocalCamerasConfig(cfg); err != nil {
			return err
		}
	}

	config.SetCameraConfigs(cfg.Cameras)
	moduleConfig = cfg

	// The HTTP server is owned by the application; the port and trusted proxies
	// still come from the Replays configuration file.
	httpServer.SetPort(cfg.Port)
	httpServer.SetTrustedProxies(cfg.TrustedProxies)
	httpServer.SetAvailability(httpServer.ModuleAvailability{Cameras: opts.CamerasAvailable, Replays: opts.Enabled})
	if !opts.Enabled {
		return nil
	}

	if err := recording.InitializeFFmpeg(); err != nil {
		logging.WarningLogger.Printf("Warning: %v", err)
	}
	if err := recording.EnsureCompatibleFFmpegForRecording(cfg.Cameras); err != nil {
		logging.WarningLogger.Printf("Warning: failed to switch to compatible ffmpeg for recording: %v", err)
	}

	recording.SetNoVideo(config.NoVideo)
	recording.SetVideoDir(cfg.VideoDir)
	recording.SetVideoConfig(cfg.Width, cfg.Height, cfg.Fps)
	return nil
}

// RefreshLocalCameras applies the persisted Cameras configuration to Replays.
func RefreshLocalCameras() error {
	if !camerasAvailable || moduleConfig == nil {
		return nil
	}
	if err := syncLocalCamerasConfig(moduleConfig); err != nil {
		return err
	}
	if err := recording.EnsureCompatibleFFmpegForRecording(moduleConfig.Cameras); err != nil {
		logging.WarningLogger.Printf("Warning: failed to switch to compatible ffmpeg for recording: %v", err)
	}
	return nil
}

func syncLocalCamerasConfig(cfg *replayscfg.Config) error {
	camerasConfigPath := localCamerasConfigPath
	if camerasConfigPath == "" {
		camerasConfigPath = config.CamerasConfigPath()
	}
	preview, err := loadLocalCamerasImportPreview(camerasConfigPath)
	if err != nil {
		return fmt.Errorf("loading local cameras config %s: %w", camerasConfigPath, err)
	}
	selected, _ := selectedCamerasFirst(preview, cfg.Multicast)
	if err := applyLocalCamerasImport(cfg, preview, selected, moduleConfigPath); err != nil {
		return fmt.Errorf("using local cameras config %s: %w", camerasConfigPath, err)
	}
	cfg.Cameras = cfg.Multicast.BuildCameraConfigs()
	config.SetCameraConfigs(cfg.Cameras)
	return nil
}

// BuildUI constructs the Replays module interface inside the host window.
func BuildUI(window fyne.Window) *UI {
	cfg := moduleConfig

	titleLabel = widget.NewLabel("")
	titleLabel.TextStyle = fyne.TextStyle{Bold: true}
	updateTitle()
	selectCamerasButton := widget.NewButton(i18n.T("Select.Title"), func() {
		showSelectCamerasDialog(cfg, window)
	})
	selectCamerasButton.Importance = widget.HighImportance

	var initialStatus string
	if err := cfg.ValidateCamera(); err != nil {
		initialStatus = i18n.T("Common.Error", err)
	}

	restartButton := widget.NewButton(i18n.T("Replays.Restart"), nil) // action set below
	restartButton.Importance = widget.HighImportance                  // same colour as Restart Streams
	topContainer := container.NewVBox(titleLabel, container.NewHBox(selectCamerasButton, newConnectionRow(cfg, window), restartButton))

	statusLabel := widget.NewLabel(initialStatus)
	statusLabel.Wrapping = fyne.TextWrapWord
	statusLabel.TextStyle = fyne.TextStyle{Bold: true}
	if initialStatus == "" {
		statusLabel.Hide()
	}
	startupMessages := widget.NewLabel("")
	startupMessages.Wrapping = fyne.TextWrapWord
	startupMessages.Hide()

	host := iputils.PreferredHost()
	urlStr := fmt.Sprintf("http://%s:%d", host, cfg.Port)
	parsedURL, _ := url.Parse(urlStr)
	replaysListLabel := widget.NewLabel(i18n.T("Replays.OpenList"))
	hyperlink := widget.NewHyperlink(urlStr, parsedURL)
	var accessRow fyne.CanvasObject = widget.NewLabel("")
	if viewerAccess != nil {
		accessRow = newAccessRow(window, cfg, viewerAccess)
		viewerAccess.OnChange(func() {
			fyne.Do(func() {
				if refreshAccessDialog != nil {
					refreshAccessDialog()
				}
			})
		})
	}

	upperContent := container.NewVBox(
		topContainer,
		container.NewHBox(replaysListLabel, hyperlink),
		accessRow,
		widget.NewSeparator(),
		startupMessages,
		statusLabel,
	)
	content := container.NewPadded(upperContent)

	remoteCamerasItem := fyne.NewMenuItem(i18n.T("Import.Title"), func() {
		showRemoteCamerasImportDialog(cfg, window)
	})
	remoteCamerasItem.Disabled = camerasAvailable
	replaysMenuItems := []*fyne.MenuItem{
		fyne.NewMenuItem(i18n.T("Access.Menu"), func() {
			if viewerAccess != nil {
				showAccessDialog(window, cfg, viewerAccess)
			}
		}),
		fyne.NewMenuItem(i18n.T("Replays.OpenDirectory"), func() {
			if err := opendir.Open(cfg.VideoDir); err != nil {
				dialog.ShowError(err, window)
			}
		}),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(i18n.T("Select.Title"), func() {
			showSelectCamerasDialog(cfg, window)
		}),
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(i18n.T("Platform.Title"), func() {
			showPlatformSelection(cfg, window)
			updateTitle() // Update title after platform selection
		}),
		fyne.NewMenuItem(i18n.T("Server.Address"), func() {
			showOwlCMSServerAddress(cfg, window)
		}),
		fyne.NewMenuItemSeparator(),
		remoteCamerasItem,
	}
	var menus []*fyne.Menu

	// Register platform dialog function for monitor package
	monitor.ShowPlatformDialogFunc = func() {
		// Called from the MQTT monitor goroutine.
		fyne.Do(func() {
			showPlatformSelection(cfg, window)
		})
	}

	// Status update goroutine
	go func() {
		var hideTimer *time.Timer
		for msg := range httpServer.StatusChan {
			if hideTimer != nil {
				hideTimer.Stop()
			}

			// The web pages reload at this point; there is nothing to say here.
			text := msg.Label
			if msg.Text == "Reloading..." {
				text = i18n.T("Replays.Ready")
			}
			isError := strings.HasPrefix(msg.Text, "Error:")
			fyne.Do(func() {
				setStatusLabelText(statusLabel, text, isError)
			})

			if msg.Code == httpServer.Ready {
				hideTimer = time.AfterFunc(10*time.Second, func() {
					fyne.Do(func() {
						setStatusLabelText(statusLabel, i18n.T("Replays.Ready"), false)
					})
				})
			}
		}
	}()

	start := func(camerasStartupComplete <-chan struct{}) {
		ctx, ok := beginStartupScan()
		if !ok {
			return
		}
		startStartupScans(ctx, cfg, statusLabel, startupMessages, camerasStartupComplete)
	}
	var restartMu sync.Mutex
	restart := func() {
		go func() {
			restartMu.Lock()
			defer restartMu.Unlock()

			logging.InfoLogger.Println("Restarting replays module...")
			// The HTTP server keeps running: viewers stay connected.
			stopServices(false)
			httpServer.SetAvailability(httpServer.ModuleAvailability{Cameras: camerasAvailable, Replays: true})
			start(nil)
		}()
	}
	restartButton.OnTapped = restart
	replaysMenuItems = append(replaysMenuItems,
		fyne.NewMenuItemSeparator(),
		fyne.NewMenuItem(i18n.T("Replays.Restart"), restart),
	)
	menus = []*fyne.Menu{
		fyne.NewMenu(i18n.T("Main.Replays"), replaysMenuItems...),
	}

	setCamerasAvailable := func(available bool) {
		camerasAvailable = available
		remoteCamerasItem.Disabled = available
	}

	return &UI{
		Content:             content,
		Menus:               menus,
		Start:               start,
		SetCamerasAvailable: setCamerasAvailable,
		ShowAccessTokens: func() {
			if viewerAccess != nil {
				showAccessDialog(window, cfg, viewerAccess)
			}
		},
		window: window,
		cfg:    cfg,
	}
}
