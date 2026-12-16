package cameras

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/owlcms/video/internal/camerabridge"
	camerascfg "github.com/owlcms/video/internal/config/cameras"
	"github.com/owlcms/video/internal/logging"
)

// The HTTP bridge gives every running camera a private loopback UDP leg next to
// its normal destinations. The registry is shared with the HTTP server, which
// only looks feeds up; the lifecycle of the feeds belongs to the streams here.
var (
	bridgeRegistry *camerabridge.Registry

	bridgePortsMu sync.Mutex
	// bridgeAvoidPorts are the camera output ports the private socket must not
	// take, whatever the operating system assigns.
	bridgeAvoidPorts []int
)

// configureBridge applies the startup configuration. The setting is read once:
// changing it requires restarting Cameras.
func configureBridge(registry *camerabridge.Registry, cfg *camerascfg.Config) {
	bridgeRegistry = registry
	if registry == nil || cfg == nil {
		return
	}
	enabled := cfg.Cameras.HTTPBridge
	if enabled && !cfg.Unicast.Enabled {
		logging.WarningLogger.Printf("HTTP camera bridge is enabled but needs unicast mode; it stays off. Enable unicast, then restart Cameras.")
		enabled = false
	}
	registry.SetEnabled(enabled)
	if enabled {
		logging.InfoLogger.Printf("HTTP camera bridge enabled: cameras are served at /camera/<short ID>")
	}
}

// BridgeEnabled reports whether running cameras are served over HTTP.
func BridgeEnabled() bool {
	return bridgeRegistry != nil && bridgeRegistry.Enabled()
}

// bridgeSource describes a configured source for the feed listing.
func bridgeSource(spec sourceSpec) camerabridge.Source {
	codec := "h264"
	switch strings.ToLower(spec.Camera.PixFmt) {
	case "hevc", "h265":
		codec = "hevc"
	}
	return camerabridge.Source{
		ShortID:    spec.ShortID,
		Name:       spec.Name,
		OutputPort: spec.OutputPort,
		Codec:      codec,
		Resolution: spec.Camera.Size,
	}
}

// publishBridgeSources tells the registry which cameras are configured, so the
// listing shows stopped cameras and short IDs that conflict.
func publishBridgeSources(sources []sourceSpec) {
	if bridgeRegistry == nil {
		return
	}
	listed := make([]camerabridge.Source, 0, len(sources))
	ports := make([]int, 0, len(sources))
	for _, spec := range sources {
		listed = append(listed, bridgeSource(spec))
		if spec.OutputPort > 0 {
			ports = append(ports, spec.OutputPort)
		}
	}
	bridgeRegistry.SetSources(listed)
	bridgePortsMu.Lock()
	bridgeAvoidPorts = ports
	bridgePortsMu.Unlock()
	if bridgeRegistry.Enabled() {
		for _, spec := range sources {
			if !validShortID(spec.ShortID) {
				logging.WarningLogger.Printf("HTTP camera bridge: short ID %q of %s has characters other than letters, digits, - and _; it is served URL-escaped and may not work in every client", spec.ShortID, spec.Name)
			}
		}
		for _, conflict := range detectShortIDConflicts(sources) {
			logging.WarningLogger.Printf("HTTP camera bridge: %s; those URLs answer 409 until the short IDs are made unique", conflict)
		}
	}
}

// openBridgeFeed prepares the private loopback leg of a live stream. It returns
// nil when the bridge is off, not applicable, or could not be prepared; the
// existing UDP plan then runs without it.
func openBridgeFeed(stream *cameraStream) *camerabridge.Feed {
	if bridgeRegistry == nil || !bridgeRegistry.Enabled() || !stream.unicastMode {
		return nil
	}
	if strings.TrimSpace(stream.shortID) == "" {
		logging.WarningLogger.Printf("HTTP camera bridge: %s has no short ID and is not served", stream.camera.Name)
		return nil
	}
	bridgePortsMu.Lock()
	avoid := append([]int(nil), bridgeAvoidPorts...)
	bridgePortsMu.Unlock()
	avoid = append(avoid, stream.port)

	source := bridgeSource(sourceSpec{
		ShortID:    stream.shortID,
		Name:       stream.camera.Name,
		OutputPort: stream.port,
		Camera:     stream.camera,
	})
	feed, err := bridgeRegistry.Open(source, avoid)
	if err != nil {
		reason := err.Error()
		if errors.Is(err, camerabridge.ErrDuplicate) {
			reason = fmt.Sprintf("short ID %q is already served by another camera", stream.shortID)
		}
		logging.ErrorLogger.Printf("HTTP camera bridge unavailable for %s [%s] (port %d); streaming continues without it: %s", stream.camera.Name, stream.shortID, stream.port, reason)
		return nil
	}
	return feed
}

// bridgeOutputURL is the ffmpeg output URL of the private leg, or "" without one.
func bridgeOutputURL(feed *camerabridge.Feed) string {
	if feed == nil {
		return ""
	}
	return fmt.Sprintf("udp://127.0.0.1:%d?pkt_size=%d", feed.Port(), camerascfg.PktSize)
}

// validShortID reports whether a short ID is made only of letters, digits, '-'
// and '_', which is what the editor accepts for new short IDs.
func validShortID(shortID string) bool {
	if shortID == "" {
		return false
	}
	for _, r := range shortID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}
