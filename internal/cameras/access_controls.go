package cameras

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"github.com/owlcms/video/internal/access"
	"github.com/owlcms/video/internal/camerabridge"
)

// AccessControls connects the Cameras page to the Video access tokens, which
// open the cameras as they open the replays. Replays owns the token dialog and
// the access row; the host passes them in.
type AccessControls struct {
	Service *access.Service
	// ManageTokens opens the access token dialog, where each token's row copies
	// the camera addresses with that token.
	ManageTokens func()
	// NewAccessRow makes the row that requires access tokens or opens access.
	NewAccessRow func() fyne.CanvasObject
}

var (
	accessControls AccessControls
	// accessRowSlot holds the access row of the Configuration page, which is
	// built before Replays can supply it.
	accessRowSlot = container.NewStack()
)

// SetAccessControls is called by the host once Replays has built its interface,
// before the event loop runs.
func SetAccessControls(controls AccessControls) {
	accessControls = controls
	accessRowSlot.Objects = nil
	if controls.NewAccessRow != nil {
		accessRowSlot.Add(controls.NewAccessRow())
	}
	accessRowSlot.Refresh()
}

// newAccessRow is the place of the access row on the Configuration page.
func newAccessRow() fyne.CanvasObject {
	return accessRowSlot
}

func manageAccess() {
	if accessControls.ManageTokens != nil {
		accessControls.ManageTokens()
	}
}

// copyBridgeURL copies the browser address of a camera, for an OBS Browser
// Source or a Tracker page, in a form that works. While access is open, that is
// the plain address. Once access tokens are in use, the address needs one, and
// which one depends on whom it is for: the token dialog opens, and the camera
// button of a token's row copies the address with that token. shortID is the
// applied short ID of the row: an edit that is not applied yet has no address.
func copyBridgeURL(window fyne.Window, shortID string, status func(string)) {
	id := strings.TrimSpace(shortID)
	if bridgeRegistry == nil || !bridgeRegistry.Enabled() {
		status("Cameras are not served to browsers. Tick Serve cameras to browsers, then use Restart Streams.")
		return
	}
	if id == "" {
		status("This camera has no short ID, so it has no browser address.")
		return
	}
	state := access.StateOpen
	if accessControls.Service != nil {
		state, _ = accessControls.Service.ViewerState()
	}
	switch state {
	case access.StateOpen:
		window.Clipboard().SetContent(bridgeBaseURL() + camerabridge.PagePath(id))
		status("Copied the address of camera " + id)
	case access.StateUnavailable:
		status("The token file is unreadable, so nobody can view the cameras. Repair it in Access Tokens....")
		manageAccess()
	default:
		status("Access tokens are in use: copy the address of camera " + id + " from the row of the token to use.")
		manageAccess()
	}
}
