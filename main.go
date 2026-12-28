package main

import (
	"flag"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"sync"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/owlcms/video/internal/access"
	"github.com/owlcms/video/internal/assets"
	"github.com/owlcms/video/internal/camerabridge"
	"github.com/owlcms/video/internal/cameras"
	"github.com/owlcms/video/internal/config"
	"github.com/owlcms/video/internal/httpServer"
	"github.com/owlcms/video/internal/i18n"
	"github.com/owlcms/video/internal/logging"
	"github.com/owlcms/video/internal/menubar"
	"github.com/owlcms/video/internal/opendir"
	"github.com/owlcms/video/internal/replays"
	"github.com/owlcms/video/internal/videoconfig"
)

// moduleSelection is the set of modules whose tabs are visible.
type moduleSelection struct {
	cameras bool
	replays bool
}

const (
	moduleCamerasPreferenceKey = "modules.cameras"
	moduleReplaysPreferenceKey = "modules.replays"
)

func main() {
	configDir := flag.String("configDir", "", "directory containing cameras.toml, replays.toml, and ffmpeg.toml (default: ./"+videoconfig.DefaultRoot+")")
	extractConfig := flag.Bool("extractConfig", false, "create missing configuration files in configDir and exit")
	enableCameras := flag.Bool("cameras", false, "force the Cameras module visible for this launch")
	disableCameras := flag.Bool("no-cameras", false, "force the Cameras module hidden for this launch")
	enableReplays := flag.Bool("replays", false, "force the Replays module visible for this launch")
	disableReplays := flag.Bool("no-replays", false, "force the Replays module hidden for this launch")
	includeAll := flag.Bool("all", false, "include all camera sources, including raw formats (typically integrated cameras)")
	startPort := flag.Int("startport", 0, "starting port for multicast allocation (overrides cameras.toml)")
	simulate := flag.Bool("simulate", false, "simulate captures: Cameras hides built-in cameras and does not start streams; Replays creates empty replay files instead of recording")
	flag.Parse()
	config.SetNoVideo(*simulate)

	paths, err := videoconfig.Resolve(*configDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	// Every legacy config.GetInstallDir() consumer must see the same directory.
	config.ConfigDir = paths.Root
	if *extractConfig {
		if err := paths.ExtractDefaults(); err != nil {
			fmt.Fprintf(os.Stderr, "extract configuration: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Created video configuration files in: %s\n", paths.Root)
		return
	}
	if err := paths.Validate(); err != nil {
		fmt.Fprintf(os.Stderr, "%v\nRun with --extractConfig to create the required files.\n", err)
		os.Exit(1)
	}

	if err := logging.InitWithFile(filepath.Join(paths.Root, "logs"), "video.log"); err != nil {
		fmt.Fprintf(os.Stderr, "initialize logging: %v\n", err)
		os.Exit(1)
	}
	logging.InfoLogger.Printf("Video security directory: %s", config.SecurityDir())
	var accessOptions []access.Option
	if keyFile, err := access.DefaultKeyFile(); err != nil {
		logging.ErrorLogger.Printf("Camera token encryption key location unavailable, the key will be kept beside the access file: %v", err)
	} else {
		accessOptions = append(accessOptions, access.WithKeyFile(keyFile))
	}
	viewerAccess := access.Open(config.SecurityDir(), accessOptions...)
	httpServer.SetAccess(viewerAccess)
	if err := viewerAccess.LoadError(); err != nil {
		logging.ErrorLogger.Printf("Video access configuration unavailable: %v", err)
	}

	os.Setenv("FYNE_TELEMETRY", "0")
	if err := i18n.TranslateFyne(); err != nil {
		logging.WarningLogger.Printf("Failed to translate the texts of Fyne: %v", err)
	}
	myApp := app.NewWithID("app.owlcms.video")
	selection, err := resolveSelection(loadModuleSelection(myApp.Preferences()), *enableCameras, *disableCameras, *enableReplays, *disableReplays)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	replaysAvailable := selection.replays

	// One registry is shared by the Cameras streams, which publish their feeds,
	// and the HTTP server, which only looks them up.
	bridge := camerabridge.NewRegistry(camerabridge.Options{
		Info: logging.InfoLogger,
		Warn: logging.WarningLogger,
	})
	httpServer.SetCameraBridge(bridge)

	if err := cameras.Init(cameras.Options{
		CamerasConfigPath: paths.Cameras,
		FFmpegConfigPath:  paths.FFmpeg,
		IncludeAll:        *includeAll,
		StartPort:         *startPort,
		Bridge:            bridge,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	if err := replays.Init(replays.Options{
		ConfigPath:        paths.Replays,
		CamerasConfigPath: paths.Cameras,
		CamerasAvailable:  selection.cameras,
		Enabled:           replaysAvailable,
		Access:            viewerAccess,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}

	myApp.Settings().SetTheme(cameras.Theme(theme.DefaultTheme()))
	cameras.SetAppIcon(myApp)
	window := myApp.NewWindow("OWLCMS Video")
	window.SetIcon(assets.IconResource)
	window.Resize(cameras.WindowSize())
	window.CenterOnScreen()

	camerasUI := cameras.BuildUI(window)
	replaysUI := replays.BuildUI(window)
	// The access tokens open the replays and the cameras alike. Replays owns the
	// token dialog; its rows copy the camera addresses served to browsers.
	cameras.SetAccessControls(cameras.AccessControls{
		Service:      viewerAccess,
		ManageTokens: replaysUI.ShowAccessTokens,
		NewAccessRow: replaysUI.NewAccessRow,
	})
	replays.SetCameraLinks(func() []string {
		if !bridge.Enabled() {
			return nil
		}
		var shortIDs []string
		for _, feed := range bridge.List() {
			if feed.State != camerabridge.StateConflict {
				shortIDs = append(shortIDs, feed.ShortID)
			}
		}
		return shortIDs
	})

	// Monitoring shows the cameras, with the replays information under them.
	monitoringContent := container.NewStack()
	monitoringTab := container.NewTabItem(i18n.T("Main.Monitoring"), monitoringContent)
	configurationTab := container.NewTabItem(i18n.T("Main.Configuration"), camerasUI.Configuration)
	tabs := container.NewAppTabs()

	var (
		mainMenu                 *fyne.MainMenu
		camerasItem, replaysItem *fyne.MenuItem
	)
	refreshTabs := func() {
		if !selection.cameras && !selection.replays {
			selection.cameras = true
		}
		visible := []*container.TabItem{monitoringTab}
		if selection.cameras {
			visible = append(visible, configurationTab)
		}
		monitoringContent.Objects = []fyne.CanvasObject{
			monitoringLayout(camerasUI, replaysUI.Content, selection),
		}
		monitoringContent.Refresh()
		replaysUI.SetCamerasAvailable(selection.cameras)
		camerasItem.Checked = selection.cameras
		replaysItem.Checked = selection.replays
		tabs.SetItems(visible)
		tabs.Select(visible[0])
		if mainMenu != nil {
			mainMenu.Refresh()
		}
	}

	camerasItem = fyne.NewMenuItem(i18n.T("Main.Cameras"), func() {
		selection.cameras = !selection.cameras
		refreshTabs()
		saveModuleSelection(myApp.Preferences(), selection)
		if selection.cameras {
			go func() {
				if err := replays.RefreshLocalCameras(); err != nil {
					logging.ErrorLogger.Printf("Failed to refresh Replays from local Cameras config: %v", err)
				}
			}()
		}
	})
	replaysItem = fyne.NewMenuItem(i18n.T("Main.Replays"), func() {
		selection.replays = !selection.replays
		refreshTabs()
		saveModuleSelection(myApp.Preferences(), selection)
	})

	var shutdownOnce sync.Once
	shutdownModules := func() {
		shutdownOnce.Do(func() {
			camerasUI.Stop()
			replays.Shutdown()
			httpServer.Stop()
		})
	}
	quit := func() {
		window.SetCloseIntercept(nil)
		shutdownModules()
		myApp.Quit()
	}
	requestQuit := func() {
		confirmVideoShutdown(window, selection.cameras, replaysAvailable, quit)
	}

	quitItem := fyne.NewMenuItem(i18n.T("Menu.Quit"), requestQuit)
	// Otherwise Fyne looks for its own word for Quit, and adds an item that does
	// not ask for a confirmation when it does not find it.
	quitItem.IsQuit = true
	menus := []*fyne.Menu{
		fyne.NewMenu(i18n.T("Menu.File"),
			fyne.NewMenuItem(i18n.T("Menu.OpenDirectory"), func() {
				if err := opendir.Open(paths.Root); err != nil {
					dialog.ShowError(err, window)
				}
			}),
			fyne.NewMenuItemSeparator(),
			quitItem,
		),
		fyne.NewMenu(i18n.T("Menu.Modules"), camerasItem, replaysItem),
	}
	menus = append(menus, camerasUI.Menus...)
	menus = append(menus, replaysUI.Menus...)
	menus = append(menus, fyne.NewMenu(i18n.T("Menu.Help"),
		fyne.NewMenuItem(i18n.T("Menu.About"), func() {
			dialog.ShowInformation(i18n.T("Menu.About"),
				i18n.T("About.Version", config.GetProgramVersion()), window)
		}),
	))

	mainMenu = fyne.NewMainMenu(menus...)
	refreshTabs()
	window.SetMainMenu(mainMenu)
	window.SetContent(menubar.WithDarwinMenu(mainMenu, tabs))
	window.SetCloseIntercept(requestQuit)

	sigChan := make(chan os.Signal, 1)
	notifyTermination(sigChan)
	go func() {
		sig := <-sigChan
		// Fyne handles this signal too and quits the app itself. Queuing our
		// own quit races with that: once Fyne has terminated GLFW, a queued
		// fyne.Do runs on this goroutine and closing the window panics.
		// Only the modules are stopped here, unless Fyne ignores the signal.
		shutdownModules()
		if mustQuitOnSignal(sig) {
			fyne.Do(myApp.Quit)
		}
	}()

	window.Show()
	if err := httpServer.Start(); err != nil {
		logging.ErrorLogger.Printf("Failed to start HTTP server: %v", err)
	}
	if selection.cameras {
		camerasUI.Start()
	}
	if replaysAvailable {
		if selection.cameras {
			replaysUI.Start(camerasUI.StartupComplete)
		} else {
			replaysUI.Start(nil)
		}
	}
	myApp.Run()

	shutdownModules()
}

// monitoringLayout arranges the Monitoring tab for the selected modules. The
// replays information sits under the camera table.
func monitoringLayout(camerasUI *cameras.UI, replaysInfo fyne.CanvasObject, selection moduleSelection) fyne.CanvasObject {
	camerasUI.SetMonitoringFooter(nil)
	if !selection.cameras {
		return replaysInfo
	}
	if selection.replays {
		gap := canvas.NewRectangle(color.Transparent)
		gap.SetMinSize(fyne.NewSize(0, 4*theme.Padding()))
		camerasUI.SetMonitoringFooter(container.NewVBox(gap, widget.NewSeparator(), replaysInfo))
	}
	return camerasUI.Monitoring
}

func loadModuleSelection(preferences fyne.Preferences) moduleSelection {
	return moduleSelection{
		cameras: preferences.BoolWithFallback(moduleCamerasPreferenceKey, true),
		replays: preferences.BoolWithFallback(moduleReplaysPreferenceKey, true),
	}
}

func saveModuleSelection(preferences fyne.Preferences, selection moduleSelection) {
	preferences.SetBool(moduleCamerasPreferenceKey, selection.cameras)
	preferences.SetBool(moduleReplaysPreferenceKey, selection.replays)
}

// resolveSelection applies temporary CLI overrides to the saved module selection.
func resolveSelection(selection moduleSelection, enableCameras, disableCameras, enableReplays, disableReplays bool) (moduleSelection, error) {
	if enableCameras && disableCameras {
		return moduleSelection{}, fmt.Errorf("--cameras and --no-cameras are mutually exclusive")
	}
	if enableReplays && disableReplays {
		return moduleSelection{}, fmt.Errorf("--replays and --no-replays are mutually exclusive")
	}

	if enableCameras {
		selection.cameras = true
	}
	if disableCameras {
		selection.cameras = false
	}
	if enableReplays {
		selection.replays = true
	}
	if disableReplays {
		selection.replays = false
	}
	if !selection.cameras && !selection.replays {
		return moduleSelection{}, fmt.Errorf("at least one of the Cameras or Replays modules must be enabled")
	}
	return selection, nil
}

func confirmVideoShutdown(window fyne.Window, camerasActive, replaysActive bool, proceed func()) {
	var message string
	switch {
	case camerasActive && replaysActive:
		message = i18n.T("Exit.CamerasAndReplays")
	case camerasActive:
		message = i18n.T("Exit.Cameras")
	case replaysActive:
		message = i18n.T("Exit.Replays")
	default:
		proceed()
		return
	}

	confirmDialog := dialog.NewConfirm(i18n.T("Exit.Title"), message, func(confirm bool) {
		if confirm {
			logging.InfoLogger.Println("User requested application shutdown")
			proceed()
		}
	}, window)
	confirmDialog.SetDismissText(i18n.T("Common.Cancel"))
	confirmDialog.SetConfirmText(i18n.T("Exit.Button"))
	confirmDialog.Show()
}
