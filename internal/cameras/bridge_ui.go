package cameras

import (
	"errors"
	"fmt"
	"net"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
	camerascfg "github.com/owlcms/video/internal/config/cameras"
	"github.com/owlcms/video/internal/httpServer"
	"github.com/owlcms/video/internal/i18n"
	"github.com/owlcms/video/internal/iputils"
	"github.com/owlcms/video/internal/logging"
)

// newBridgeCheck is the checkbox that switches the HTTP camera bridge on and
// off. It saves the setting at once; the streams pick it up at the next Restart
// Streams, because the bridge output is part of each ffmpeg command.
func newBridgeCheck(window fyne.Window, status func(string)) *widget.Check {
	check := widget.NewCheck(i18n.T("Bridge.Serve"), nil)
	check.SetChecked(camerasConfig != nil && camerasConfig.Cameras.HTTPBridge)
	check.OnChanged = func(enabled bool) {
		if camerasConfig == nil || camerasConfig.Cameras.HTTPBridge == enabled {
			return
		}
		camerasConfig.Cameras.HTTPBridge = enabled
		if err := camerascfg.SaveConfig(camerasConfig); err != nil {
			camerasConfig.Cameras.HTTPBridge = !enabled
			check.SetChecked(!enabled)
			dialog.ShowError(errors.New(i18n.T("Common.SaveFailed", err)), window)
			return
		}
		logging.InfoLogger.Printf("Serve cameras to browsers set to %t; applies at the next Restart Streams", enabled)
		switch {
		case enabled && !camerasConfig.Unicast.Enabled:
			status(i18n.T("Bridge.NeedsUnicast"))
		case enabled:
			status(i18n.T("Bridge.ToStart", i18n.T("Cameras.RestartStreams")))
			dialog.ShowInformation(i18n.T("Bridge.Serve"), i18n.T("Bridge.Warning"), window)
		default:
			status(i18n.T("Bridge.ToStop", i18n.T("Cameras.RestartStreams")))
		}
	}
	return check
}

// bridgeBaseURL is the address other machines use to reach the Video server.
func bridgeBaseURL() string {
	return "http://" + net.JoinHostPort(iputils.PreferredHost(), fmt.Sprint(httpServer.Port()))
}
