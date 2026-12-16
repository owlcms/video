package httpServer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/owlcms/video/internal/camerabridge"
)

func cameraTestDatagram(cc int, marker byte) []byte {
	out := make([]byte, 0, 7*camerabridge.TSPacketSize)
	for i := 0; i < 7; i++ {
		packet := make([]byte, camerabridge.TSPacketSize)
		packet[0] = 0x47
		packet[1] = 0x01
		packet[2] = 0x00
		packet[3] = 0x10 | byte((cc+i)&0x0F)
		packet[4] = marker
		out = append(out, packet...)
	}
	return out
}

func sendCameraData(t *testing.T, feed *camerabridge.Feed, datagrams ...[]byte) {
	t.Helper()
	conn, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: feed.Port()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, datagram := range datagrams {
		if _, err := conn.Write(datagram); err != nil {
			t.Fatal(err)
		}
	}
}

// useCameraBridge installs a registry for the test and returns a server whose
// router has the given availability.
func useCameraBridge(t *testing.T, options camerabridge.Options, availability ModuleAvailability) (*camerabridge.Registry, *httptest.Server) {
	t.Helper()
	registry := camerabridge.NewRegistry(options)
	registry.SetEnabled(true)
	previous := cameraBridge
	cameraBridge = registry
	t.Cleanup(func() { cameraBridge = previous })
	server := httptest.NewServer(newRouter(availability))
	t.Cleanup(server.Close)
	return registry, server
}

func fetchStatus(t *testing.T, method, url string) int {
	t.Helper()
	request, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

func TestCameraRoutesAnswerWithTheContractStatuses(t *testing.T) {
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	registry.SetSources([]camerabridge.Source{{ShortID: "C1"}, {ShortID: "C2"}, {ShortID: "D"}, {ShortID: "d"}})
	feed, err := registry.Open(camerabridge.Source{ShortID: "C1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()

	cases := []struct {
		path string
		want int
	}{
		{"/camera/C1", http.StatusOK},
		{"/camera/c1", http.StatusOK}, // case-insensitive
		{"/camera/C2", http.StatusOK}, // known but stopped: the page recovers by itself
		{"/camera/NOPE", http.StatusNotFound},
		{"/camera/D", http.StatusConflict},
		{"/api/cameras/stream/C2", http.StatusServiceUnavailable},
		{"/api/cameras/stream/NOPE", http.StatusNotFound},
		{"/api/cameras/stream/d", http.StatusConflict},
		{"/api/cameras/live", http.StatusOK},
		{"/camera/assets/mpegts.min.js", http.StatusOK},
		{"/camera/assets/player.js", http.StatusOK},
		{"/camera/assets/mpegts.VERSION.txt", http.StatusNotFound},
	}
	for _, c := range cases {
		if got := fetchStatus(t, http.MethodGet, server.URL+c.path); got != c.want {
			t.Errorf("GET %s = %d, want %d", c.path, got, c.want)
		}
	}
	for _, path := range []string{"/camera/C1", "/api/cameras/stream/C1", "/api/cameras/live"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			if got := fetchStatus(t, method, server.URL+path); got != http.StatusMethodNotAllowed {
				t.Errorf("%s %s = %d, want 405", method, path, got)
			}
		}
	}
}

func TestCameraRoutesAreHiddenWhenBridgeDisabled(t *testing.T) {
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	registry.SetSources([]camerabridge.Source{{ShortID: "C1"}})
	registry.SetEnabled(false)
	for _, path := range []string{"/camera/C1", "/api/cameras/stream/C1", "/api/cameras/live"} {
		if got := fetchStatus(t, http.MethodGet, server.URL+path); got != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 while disabled", path, got)
		}
	}
}

// Router matrix: the feed exists only where the Cameras module is available.
func TestCameraRoutesFollowModuleAvailability(t *testing.T) {
	for _, mode := range []struct {
		name         string
		availability ModuleAvailability
		wantCamera   int
		wantReplays  int
	}{
		{"cameras only", ModuleAvailability{Cameras: true}, http.StatusOK, http.StatusServiceUnavailable},
		{"combined", ModuleAvailability{Cameras: true, Replays: true}, http.StatusOK, http.StatusNotFound},
		{"replays only", ModuleAvailability{Replays: true}, http.StatusServiceUnavailable, http.StatusNotFound},
		{"neither", ModuleAvailability{}, http.StatusServiceUnavailable, http.StatusServiceUnavailable},
	} {
		t.Run(mode.name, func(t *testing.T) {
			registry, server := useCameraBridge(t, camerabridge.Options{}, mode.availability)
			registry.SetSources([]camerabridge.Source{{ShortID: "C1"}})
			if got := fetchStatus(t, http.MethodGet, server.URL+"/camera/C1"); got != mode.wantCamera {
				t.Errorf("camera page = %d, want %d", got, mode.wantCamera)
			}
			// With Replays available the root page needs a video directory; only
			// its unavailability is checked here.
			got := fetchStatus(t, http.MethodGet, server.URL+"/api/replay-state")
			if (got == http.StatusServiceUnavailable) != (mode.wantReplays == http.StatusServiceUnavailable) {
				t.Errorf("replay-state = %d, unavailable expected %t", got, mode.wantReplays == http.StatusServiceUnavailable)
			}
		})
	}
}

func TestCameraPageIsAPlainPlayerShell(t *testing.T) {
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	registry.SetSources([]camerabridge.Source{{ShortID: "C 1"}})
	response, err := http.Get(server.URL + "/camera/C%201")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	page := string(body)
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("status %d, type %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	for _, want := range []string{`data-stream="../api/cameras/stream/C%201"`, `src="assets/mpegts.min.js"`, `src="assets/player.js"`, "muted"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, unwanted := range []string{"controls", "http://", "https://"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("page contains %q", unwanted)
		}
	}
	if response.Header.Get("X-Frame-Options") != "" || strings.Contains(response.Header.Get("Content-Security-Policy"), "frame-ancestors") {
		t.Error("the page must be embeddable in a Tracker iframe")
	}
}

func TestCameraStreamDeliversBeforeEOFToEveryViewer(t *testing.T) {
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	feed, err := registry.Open(camerabridge.Source{ShortID: "C1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()

	type viewer struct {
		response *http.Response
	}
	var viewers []viewer
	for i := 0; i < 2; i++ {
		response, err := http.Get(server.URL + "/api/cameras/stream/C1")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "video/mp2t" {
			t.Fatalf("viewer %d: status %d, type %q", i, response.StatusCode, response.Header.Get("Content-Type"))
		}
		if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Content-Length") != "" || response.Header.Get("Content-Encoding") != "" {
			t.Fatalf("viewer %d: headers %v", i, response.Header)
		}
		if response.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("viewer %d: unexpected CORS header", i)
		}
		viewers = append(viewers, viewer{response})
	}
	deadline := time.Now().Add(5 * time.Second)
	for feed.Viewers() != 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}

	var sent []byte
	for i := 0; i < 20; i++ {
		datagram := cameraTestDatagram(i*7, byte(i))
		sent = append(sent, datagram...)
		sendCameraData(t, feed, datagram)
	}
	for i, v := range viewers {
		got := make([]byte, len(sent))
		done := make(chan error, 1)
		go func() { _, err := io.ReadFull(v.response.Body, got); done <- err }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("viewer %d: %v", i, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("viewer %d: no data before EOF", i)
		}
		if !bytes.Equal(got, sent) {
			t.Fatalf("viewer %d received different bytes", i)
		}
	}
}

func TestCameraStreamRefusesViewersBeyondTheLimit(t *testing.T) {
	registry, server := useCameraBridge(t, camerabridge.Options{MaxViewers: 1}, ModuleAvailability{Cameras: true})
	feed, _ := registry.Open(camerabridge.Source{ShortID: "C1"}, nil)
	defer feed.Close()

	first, err := http.Get(server.URL + "/api/cameras/stream/C1")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Body.Close()
	if got := fetchStatus(t, http.MethodGet, server.URL+"/api/cameras/stream/C1"); got != http.StatusTooManyRequests {
		t.Fatalf("second viewer = %d, want 429", got)
	}
}

func TestCameraStreamEndsWhenTheCameraStops(t *testing.T) {
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	feed, _ := registry.Open(camerabridge.Source{ShortID: "C1"}, nil)
	response, err := http.Get(server.URL + "/api/cameras/stream/C1")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	deadline := time.Now().Add(5 * time.Second)
	for feed.Viewers() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	feed.Close()

	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, response.Body); done <- err }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the response did not end after the camera stopped")
	}
}

func TestCameraListingHasNoPrivateAddress(t *testing.T) {
	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	registry.SetSources([]camerabridge.Source{{ShortID: "C1", Name: "Left", OutputPort: 9001, Codec: "h264", Resolution: "1920x1080"}, {ShortID: "C2", OutputPort: 9002}})
	feed, _ := registry.Open(camerabridge.Source{ShortID: "C1", Name: "Left", OutputPort: 9001}, nil)
	defer feed.Close()

	response, err := http.Get(server.URL + "/api/cameras/live")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Error("the listing must not carry wildcard CORS headers")
	}
	var listing struct {
		Enabled bool `json:"enabled"`
		Feeds   []struct {
			ShortID    string `json:"shortId"`
			State      string `json:"state"`
			OutputPort int    `json:"outputPort"`
			PagePath   string `json:"pagePath"`
			StreamPath string `json:"streamPath"`
		} `json:"feeds"`
	}
	if err := json.Unmarshal(body, &listing); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if !listing.Enabled || len(listing.Feeds) != 2 || listing.Feeds[0].State != "live" || listing.Feeds[1].State != "stopped" ||
		listing.Feeds[0].PagePath != "/camera/C1" || listing.Feeds[0].StreamPath != "/api/cameras/stream/C1" || listing.Feeds[0].OutputPort != 9001 {
		t.Fatalf("listing = %s", body)
	}
	if strings.Contains(string(body), fmt.Sprint(feed.Port())) || strings.Contains(string(body), "127.0.0.1") {
		t.Fatalf("listing reveals the private bridge address: %s", body)
	}
}

// Stopping the server at quit must not wait out its timeout on viewers.
func TestStopDisconnectsCameraViewersPromptly(t *testing.T) {
	resetLifecycle(t)
	registry := camerabridge.NewRegistry(camerabridge.Options{})
	registry.SetEnabled(true)
	previous := cameraBridge
	t.Cleanup(func() { cameraBridge = previous })
	SetCameraBridge(registry)

	port := freePort(t)
	SetPort(port)
	SetAvailability(ModuleAvailability{Cameras: true})
	if err := Start(); err != nil {
		t.Fatal(err)
	}
	feed, _ := registry.Open(camerabridge.Source{ShortID: "C1"}, nil)
	defer feed.Close()

	response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/cameras/stream/C1", port))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	deadline := time.Now().Add(5 * time.Second)
	for feed.Viewers() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if response.StatusCode != http.StatusOK || feed.Viewers() != 1 {
		t.Fatalf("viewer not attached: status %d, viewers %d", response.StatusCode, feed.Viewers())
	}

	started := time.Now()
	Stop()
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("Stop() took %v with a viewer connected", elapsed)
	}
	select {
	case <-feed.Done():
		t.Fatal("stopping the server closed the feed")
	default:
	}
}
