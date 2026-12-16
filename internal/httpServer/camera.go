package httpServer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/mux"
	"github.com/owlcms/video/internal/access"
	"github.com/owlcms/video/internal/camerabridge"
	"github.com/owlcms/video/internal/logging"
)

const (
	// cameraWriteTimeout bounds a single write to a viewer. It is refreshed
	// before every write, so a long stream is never cut by it.
	cameraWriteTimeout = 10 * time.Second
	// cameraIdleTimeout ends a stream that delivers nothing, so the page can
	// reconnect.
	cameraIdleTimeout = 10 * time.Second
)

// cameraBridge is the registry of running cameras, shared with the Cameras
// module. The server only looks feeds up; their lifecycle is not its concern.
var cameraBridge *camerabridge.Registry

// cameraPlayerAssets are the only files served under /camera/assets/.
var cameraPlayerAssets = map[string]bool{
	"mpegts.min.js": true,
	"player.js":     true,
}

// SetCameraBridge gives the server the registry of running cameras and ends the
// viewers' streams when the server stops, so that shutdown does not wait for
// them. It must be called before Start.
func SetCameraBridge(registry *camerabridge.Registry) {
	cameraBridge = registry
	if registry != nil {
		RegisterOnShutdown(registry.CloseViewers)
	}
}

func init() {
	RegisterRoutes(registerCameraRoutes)
}

func registerCameraRoutes(router *mux.Router, available func() ModuleAvailability) {
	camerasOnly := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !available().Cameras {
				handleCamerasUnavailable(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	// The assets are registered first: "assets" would otherwise be taken for a short ID.
	//
	// The cameras use the Video access tokens, like the replays: open while
	// there is none. The page keeps the token of its link and hands it to its
	// own stream request, so that it works in an OBS source or in a Tracker
	// iframe without a sign-in cookie.
	router.Handle("/camera/assets/{name}", camerasOnly(http.HandlerFunc(handleCameraAsset))).Methods(http.MethodGet)
	router.Handle("/camera/{id}", camerasOnly(guardCamera(true, http.HandlerFunc(handleCameraPage)))).Methods(http.MethodGet)
	router.Handle("/api/cameras/stream/{id}", camerasOnly(guardCamera(false, http.HandlerFunc(handleCameraStream)))).Methods(http.MethodGet)
	router.Handle("/api/cameras/live", camerasOnly(guardCamera(false, http.HandlerFunc(handleCameraListing)))).Methods(http.MethodGet)
}

// lookupCamera finds the feed for the request, or answers with the error status
// and reports false. The answer is sent before any stream header is committed.
func lookupCamera(w http.ResponseWriter, r *http.Request, needLive bool) (*camerabridge.Feed, string, bool) {
	id := mux.Vars(r)["id"]
	if cameraBridge == nil {
		http.Error(w, "Camera not found", http.StatusNotFound)
		return nil, id, false
	}
	feed, status := cameraBridge.Lookup(id)
	switch status {
	case camerabridge.StatusLive:
		return feed, id, true
	case camerabridge.StatusStopped:
		if !needLive {
			return nil, id, true
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Camera is not running", http.StatusServiceUnavailable)
	case camerabridge.StatusConflict:
		http.Error(w, "Camera short ID is not unique", http.StatusConflict)
	default:
		http.Error(w, "Camera not found", http.StatusNotFound)
	}
	return nil, id, false
}

func handleCameraAsset(w http.ResponseWriter, r *http.Request) {
	name := mux.Vars(r)["name"]
	if !cameraPlayerAssets[name] {
		http.NotFound(w, r)
		return
	}
	http.StripPrefix("/camera/assets/", http.FileServer(getCameraAssets())).ServeHTTP(w, r)
}

// handleCameraPage serves the player shell. It is served even while the camera
// is stopped, so a browser opened early recovers when the camera starts.
func handleCameraPage(w http.ResponseWriter, r *http.Request) {
	if _, id, ok := lookupCamera(w, r, false); ok {
		var page bytes.Buffer
		streamURL := "../api/cameras/stream/" + url.PathEscape(id)
		if token := r.URL.Query().Get("token"); token != "" {
			streamURL += "?" + url.Values{"token": {token}}.Encode()
		}
		data := struct{ Title, StreamURL string }{
			Title: id,
			// Relative to /camera/<id>, and the same origin as the page.
			StreamURL: streamURL,
		}
		if err := templates.ExecuteTemplate(&page, "camera.html", data); err != nil {
			logging.ErrorLogger.Printf("Failed to render camera page: %v", err)
			http.Error(w, "Failed to render the camera page", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(page.Bytes())
	}
}

// handleCameraStream relays the camera's MPEG-TS until the viewer leaves, the
// camera stops, the viewer falls too far behind, or the server stops.
func handleCameraStream(w http.ResponseWriter, r *http.Request) {
	feed, id, ok := lookupCamera(w, r, true)
	if !ok {
		return
	}
	subscription, err := feed.Subscribe()
	if err != nil {
		if errors.Is(err, camerabridge.ErrCapacity) {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Too many viewers", http.StatusTooManyRequests)
		} else {
			http.Error(w, "Camera is not running", http.StatusServiceUnavailable)
		}
		return
	}
	defer subscription.Close()

	header := w.Header()
	header.Set("Content-Type", "video/mp2t")
	header.Set("Cache-Control", "no-store")
	// No Content-Length and no compression: the stream is open-ended. Reverse
	// proxies must not buffer it.
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	controller := http.NewResponseController(w)
	if err := controller.Flush(); err != nil {
		return
	}
	for {
		batch, err := subscription.Next(r.Context(), cameraIdleTimeout)
		if err != nil {
			if !errors.Is(err, context.Canceled) && !errors.Is(err, camerabridge.ErrClosed) {
				logging.InfoLogger.Printf("Camera %s viewer ended: %v", id, err)
			}
			return
		}
		for _, chunk := range batch {
			// A viewer that stops reading is cut after the write timeout, not
			// at the end of the response.
			_ = controller.SetWriteDeadline(time.Now().Add(cameraWriteTimeout))
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		if err := controller.Flush(); err != nil {
			return
		}
	}
}

type cameraListing struct {
	Enabled bool                    `json:"enabled"`
	Feeds   []camerabridge.FeedInfo `json:"feeds"`
}

// handleCameraListing lists the feeds so that clients can map names and replay
// camera numbers to short IDs. It reveals no private bridge address. The
// response carries no CORS headers: a Tracker page that needs the data from
// JavaScript on another origin requires an explicit policy first.
func handleCameraListing(w http.ResponseWriter, r *http.Request) {
	if cameraBridge == nil || !cameraBridge.Enabled() {
		http.Error(w, "Camera bridge is disabled", http.StatusNotFound)
		return
	}
	listing := cameraListing{Enabled: true, Feeds: cameraBridge.List()}
	if listing.Feeds == nil {
		listing.Feeds = []camerabridge.FeedInfo{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(listing); err != nil {
		logging.WarningLogger.Printf("Failed to write the camera listing: %v", err)
	}
}

// guardCamera lets a request through when access is open, when it carries an
// access token (as ?token= or a Bearer header), or when the browser signed in.
// Unlike the replay pages it does not trade the token for a cookie and redirect:
// the camera page keeps the token, because an OBS source or a Tracker iframe
// may not send a cookie. A page that is refused says so in words; the others
// answer 401.
func guardCamera(page bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if replayAccess == nil {
			next.ServeHTTP(w, r)
			return
		}
		token, explicit, validSyntax := credentials(r)
		addr, _ := clientOf(r)
		route := r.URL.EscapedPath()
		if explicit && throttled(addr, false) {
			logRefusal(addr, route, "blocked for a minute after too many failed attempts")
			sendThrottle(w)
			return
		}
		decision := access.Invalid
		switch {
		case explicit && validSyntax:
			_, decision = replayAccess.VerifyViewer(token)
		case !explicit:
			if cookie, err := r.Cookie(replayAccess.CookieName()); err == nil {
				_, decision = replayAccess.VerifySession(cookie.Value)
			} else {
				_, decision = replayAccess.VerifyViewer("")
			}
		}
		if decision == access.Allowed {
			if page {
				w.Header().Set("Referrer-Policy", referrerPolicy)
			}
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Cache-Control", "private, no-store")
		logRefusal(addr, route, "cameras: "+refusalReason(decision, explicit, validSyntax))
		if decision == access.ServiceUnavailable {
			http.Error(w, "Camera access configuration is unreadable", http.StatusServiceUnavailable)
			return
		}
		if explicit && throttled(addr, true) {
			sendThrottle(w)
			return
		}
		if page {
			w.Header().Set("Referrer-Policy", referrerPolicy)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, "<!DOCTYPE html><meta charset=\"utf-8\"><body style=\"background:#000;color:#bbb;font:16px sans-serif;padding:2em\">"+
				"This camera link needs a Video access token. Copy it from Video, in Access Tokens..., from the row of the token to use.")
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="owlcms-cameras"`)
		http.Error(w, "Access token missing, wrong or expired", http.StatusUnauthorized)
	})
}
