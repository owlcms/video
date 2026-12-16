package httpServer

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/mux"
)

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

// resetLifecycle gives each test a stopped server with only the built-in camera routes.
func resetLifecycle(t *testing.T) {
	t.Helper()
	Stop()
	lifecycle.Lock()
	lifecycle.registrars = []RouteRegistrar{registerCameraRoutes}
	lifecycle.shutdownHooks = nil
	lifecycle.port = 0
	lifecycle.gate = newModuleGate(ModuleAvailability{})
	lifecycle.Unlock()
	t.Cleanup(func() {
		Stop()
		lifecycle.Lock()
		lifecycle.registrars = []RouteRegistrar{registerCameraRoutes}
		lifecycle.shutdownHooks = nil
		lifecycle.Unlock()
	})
}

func statusOf(t *testing.T, url string) int {
	t.Helper()
	response, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

func TestStartIsIdempotentAndRequiresPort(t *testing.T) {
	resetLifecycle(t)
	if err := Start(); err == nil {
		t.Fatal("Start() without a port succeeded, want an error")
	}

	port := freePort(t)
	SetPort(port)
	if err := Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if err := Start(); err != nil {
		t.Fatalf("second Start() error = %v, want it to do nothing", err)
	}
	Stop()
	Stop()
}

func TestAvailabilityChangesApplyToRunningServer(t *testing.T) {
	resetLifecycle(t)
	port := freePort(t)
	SetPort(port)
	SetAvailability(ModuleAvailability{Cameras: true})
	if err := Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	replays := fmt.Sprintf("http://127.0.0.1:%d/api/replay-state", port)
	if got := statusOf(t, replays); got != http.StatusServiceUnavailable {
		t.Fatalf("replay-state before enabling Replays = %d, want 503", got)
	}

	SetAvailability(ModuleAvailability{Cameras: true, Replays: true})
	if got := statusOf(t, replays); got == http.StatusServiceUnavailable {
		t.Fatalf("replay-state after enabling Replays = %d, want it served", got)
	}
}

func TestRegisteredRoutesAndShutdownHooks(t *testing.T) {
	resetLifecycle(t)
	port := freePort(t)
	SetPort(port)
	RegisterRoutes(func(router *mux.Router, _ func() ModuleAvailability) {
		router.HandleFunc("/module/ping", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
	})
	stopped := make(chan struct{})
	RegisterOnShutdown(func() { close(stopped) })

	if err := Start(); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if got := statusOf(t, fmt.Sprintf("http://127.0.0.1:%d/module/ping", port)); got != http.StatusNoContent {
		t.Fatalf("registered route = %d, want 204", got)
	}
	Stop()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown hook was not called by Stop()")
	}
}

func TestNewRouterIncludesRegisteredRoutes(t *testing.T) {
	resetLifecycle(t)
	RegisterRoutes(func(router *mux.Router, _ func() ModuleAvailability) {
		router.HandleFunc("/module/ping", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})
	})
	recorder := httptest.NewRecorder()
	newRouter(ModuleAvailability{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/module/ping", nil))
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("registered route = %d, want 204", recorder.Code)
	}
}
