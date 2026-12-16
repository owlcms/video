package httpServer

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/owlcms/video/internal/access"
	"github.com/owlcms/video/internal/camerabridge"
)

// protectedCameras sets up a running camera C1 and an access service without
// tokens.
func protectedCameras(t *testing.T) (*access.Service, *camerabridge.Feed, *httptest.Server) {
	t.Helper()
	service := access.Open(t.TempDir())
	SetAccess(service)
	t.Cleanup(func() { SetAccess(nil) })
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	registry.SetSources([]camerabridge.Source{{ShortID: "C1", OutputPort: 9001}})
	feed, err := registry.Open(camerabridge.Source{ShortID: "C1", OutputPort: 9001}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(feed.Close)
	return service, feed, server
}

func get(t *testing.T, url string, header ...string) (int, string) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodGet, url, nil)
	for i := 0; i+1 < len(header); i += 2 {
		request.Header.Set(header[i], header[i+1])
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Timeout: 3 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<16))
	return response.StatusCode, string(body)
}

func TestCamerasAreOpenWithoutAccessTokens(t *testing.T) {
	_, _, server := protectedCameras(t)
	for _, path := range []string{"/camera/C1", "/api/cameras/live"} {
		if code, _ := get(t, server.URL+path); code != http.StatusOK {
			t.Errorf("GET %s with no access token = %d, want 200", path, code)
		}
	}
	// A link that carries a token still works while access is open.
	code, page := get(t, server.URL+"/camera/C1?token=anything")
	if code != http.StatusOK || !strings.Contains(page, `data-stream="../api/cameras/stream/C1?token=anything"`) {
		t.Fatalf("page with a token while open = %d %q", code, page)
	}
}

// Any access token opens the cameras, as it opens the replays.
func TestCamerasNeedAnAccessTokenOnceOneExists(t *testing.T) {
	service, _, server := protectedCameras(t)
	obs, _, err := service.AddViewer("OBS")
	if err != nil {
		t.Fatal(err)
	}
	tracker, _, err := service.AddViewer("Tracker")
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/api/cameras/stream/C1", "/api/cameras/live"} {
		if code, _ := get(t, server.URL+path); code != http.StatusUnauthorized {
			t.Errorf("GET %s without a token = %d, want 401", path, code)
		}
		if code, _ := get(t, server.URL+path+"?token=wrong-token"); code != http.StatusUnauthorized {
			t.Errorf("GET %s with a wrong token = %d, want 401", path, code)
		}
	}
	for _, token := range []string{obs, tracker} {
		if code, _ := get(t, server.URL+"/api/cameras/live?token="+token); code != http.StatusOK {
			t.Errorf("listing with an access token = %d, want 200", code)
		}
	}
	if code, _ := get(t, server.URL+"/api/cameras/live", "Authorization", "Bearer "+obs); code != http.StatusOK {
		t.Errorf("listing with a Bearer token = %d, want 200", code)
	}
	// The page says what is missing, and does not reveal whether C1 exists.
	if code, body := get(t, server.URL+"/camera/C1"); code != http.StatusUnauthorized || !strings.Contains(body, "access token") {
		t.Fatalf("page without a token = %d %q, want a message about the token", code, body)
	}
	if code, _ := get(t, server.URL+"/camera/NOPE"); code != http.StatusUnauthorized {
		t.Fatalf("unknown camera without a token = %d, want 401 (no probing)", code)
	}
	// The page keeps its token, without a redirect, and hands it to its stream request.
	code, page := get(t, server.URL+"/camera/C1?token="+obs)
	if code != http.StatusOK || !strings.Contains(page, `data-stream="../api/cameras/stream/C1?token=`+obs+`"`) {
		t.Fatalf("page with a token = %d %q; it must hand the token to its stream request", code, page)
	}
}

func TestCamerasAcceptABrowserThatSignedIn(t *testing.T) {
	service, _, server := protectedCameras(t)
	if _, _, err := service.AddViewer("RAI"); err != nil {
		t.Fatal(err)
	}
	_, viewers := service.ViewerState()
	cookie, _, err := service.IssueSession(viewers[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := get(t, server.URL+"/api/cameras/live", "Cookie", service.CookieName()+"="+cookie); code != http.StatusOK {
		t.Fatalf("listing with a sign-in cookie = %d, want 200", code)
	}
	if code, _ := get(t, server.URL+"/api/cameras/live", "Cookie", service.CookieName()+"=v1.forged.0.AAAA"); code != http.StatusUnauthorized {
		t.Fatalf("listing with a forged cookie = %d, want 401", code)
	}
}

func TestCameraStreamAcceptsTheTokenOnItsUrl(t *testing.T) {
	service, feed, server := protectedCameras(t)
	token, _, _ := service.AddViewer("Tracker")
	response, err := http.Get(server.URL + "/api/cameras/stream/C1?token=" + token)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("stream with a token = %d %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	deadline := time.Now().Add(5 * time.Second)
	for feed.Viewers() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if feed.Viewers() != 1 {
		t.Fatal("the viewer is not attached")
	}
}

func TestCamerasStayClosedWhenEveryTokenExpired(t *testing.T) {
	dir := t.TempDir()
	const token = "ExpiredTok12"
	hash := sha256.Sum256([]byte(token))
	record := fmt.Sprintf(`{"version":1,"instanceId":"0a0b0c0d","sessionKey":%q,"viewer":{"tokens":[`+
		`{"id":%q,"name":"old","hash":%q,"createdAt":"2026-01-01T00:00:00Z","expiresAt":"2026-01-22T00:00:00Z"}]}}`,
		base64.StdEncoding.EncodeToString(make([]byte, 32)),
		base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		hex.EncodeToString(hash[:]))
	if err := os.WriteFile(filepath.Join(dir, "video-access.json"), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	service := access.Open(dir)
	if state, _ := service.ViewerState(); state != access.StateProtected {
		t.Fatalf("fixture not loaded: %v %v", state, service.LoadError())
	}
	SetAccess(service)
	t.Cleanup(func() { SetAccess(nil) })
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	registry.SetSources([]camerabridge.Source{{ShortID: "C1"}})

	if code, _ := get(t, server.URL+"/api/cameras/live?token="+token); code != http.StatusUnauthorized {
		t.Fatalf("expired token = %d, want 401", code)
	}
	// An expired token is not the same as none: access stays closed.
	if code, _ := get(t, server.URL+"/api/cameras/live"); code != http.StatusUnauthorized {
		t.Fatalf("cameras with only an expired token = %d, want 401, not open", code)
	}
}
