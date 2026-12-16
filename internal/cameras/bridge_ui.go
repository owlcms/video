package cameras

import (
	"fmt"
	"net"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	"github.com/owlcms/video/internal/camerabridge"
	camerascfg "github.com/owlcms/video/internal/config/cameras"
	"github.com/owlcms/video/internal/httpServer"
	"github.com/owlcms/video/internal/iputils"
	"github.com/owlcms/video/internal/logging"
)

// newBridgeCheck is the checkbox that switches the HTTP camera bridge on and
// off. It saves the setting at once; the streams pick it up at the next Restart
// Streams, because the bridge output is part of each ffmpeg command.
func newBridgeCheck(window fyne.Window, status func(string)) *widget.Check {
	check := widget.NewCheck("Serve cameras to browsers", nil)
	check.SetChecked(camerasConfig != nil && camerasConfig.Cameras.HTTPBridge)
	check.OnChanged = func(enabled bool) {
		if camerasConfig == nil || camerasConfig.Cameras.HTTPBridge == enabled {
			return
		}
		camerasConfig.Cameras.HTTPBridge = enabled
		if err := camerascfg.SaveConfig(camerasConfig); err != nil {
			camerasConfig.Cameras.HTTPBridge = !enabled
			check.SetChecked(!enabled)
			dialog.ShowError(fmt.Errorf("save Serve cameras to browsers setting: %w", err), window)
			return
		}
		logging.InfoLogger.Printf("Serve cameras to browsers set to %t; applies at the next Restart Streams", enabled)
		switch {
		case enabled && !camerasConfig.Unicast.Enabled:
			status("Serving cameras to browsers needs unicast mode, which is not enabled.")
		case enabled:
			status("Use Restart Streams to start serving the cameras to browsers.")
			dialog.ShowInformation("Serve cameras to browsers",
				"Anyone who can reach this computer on the network will be able to watch the cameras. Use it on a trusted network only.", window)
		default:
			status("Use Restart Streams to stop serving the cameras to browsers.")
		}
	}
	return check
}

// bridgeBaseURL is the address other machines use to reach the Video server.
func bridgeBaseURL() string {
	return "http://" + net.JoinHostPort(iputils.PreferredHost(), fmt.Sprint(httpServer.Port()))
}

// copyBridgeURL copies a camera's browser address, for an OBS Browser Source or
// a Tracker page. shortID is the applied short ID of the row: an edit that is
// not applied yet has no address.
func copyBridgeURL(window fyne.Window, shortID string, status func(string)) {
	id := strings.TrimSpace(shortID)
	switch {
	case bridgeRegistry == nil || !bridgeRegistry.Enabled():
		status("Cameras are not served to browsers. Tick Serve cameras to browsers, then use Restart Streams.")
	case id == "":
		status("This camera has no short ID, so it has no browser address.")
	default:
		address := bridgeBaseURL() + camerabridge.PagePath(id)
		window.Clipboard().SetContent(address)
		status("Copied the address of camera " + id)
	}
}
