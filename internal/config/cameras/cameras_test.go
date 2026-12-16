package cameras

import (
	"strings"
	"testing"
)

func TestEnsureSourceIDsKeepsRTSPSourcesUnique(t *testing.T) {
	cfg := &Config{
		RTSPSources: []RTSPSource{
			{RTSPURL: "rtsp://192.168.1.10:8554/live", Transport: "tcp"},
			{RTSPURL: "rtsp://192.168.1.10:8554/live", Transport: "udp"},
			{SourceID: "custom-source", RTSPURL: "rtsp://192.168.1.11:8554/live", Transport: "tcp"},
			{SourceID: "custom-source", RTSPURL: "rtsp://192.168.1.12:8554/live", Transport: "tcp"},
		},
	}

	cfg.ensureSourceIDs()

	seen := make(map[string]struct{}, len(cfg.RTSPSources))
	for i, src := range cfg.RTSPSources {
		if src.SourceID == "" {
			t.Fatalf("source %d has empty source ID", i)
		}
		if _, exists := seen[src.SourceID]; exists {
			t.Fatalf("source %d reused duplicate source ID %q", i, src.SourceID)
		}
		seen[src.SourceID] = struct{}{}
	}

	if cfg.RTSPSources[2].SourceID != "custom-source" {
		t.Fatalf("expected first explicit source ID to be preserved, got %q", cfg.RTSPSources[2].SourceID)
	}
	if cfg.RTSPSources[3].SourceID == "custom-source" {
		t.Fatalf("expected duplicate explicit source ID to be reassigned")
	}
	if cfg.RTSPSources[0].SourceID == cfg.RTSPSources[1].SourceID {
		t.Fatalf("expected duplicate RTSP URLs to receive unique source IDs")
	}
}

func TestApplyDefaultsMarksUnprobedRTSPSourceDirty(t *testing.T) {
	cfg := &Config{
		RTSPSources: []RTSPSource{
			{RTSPURL: "rtsp://192.168.1.10:8554/live"},
			{RTSPURL: "rtsp://192.168.1.11:8554/live", Codec: "h264", ProbeSize: "1920x1080", ProbeFPS: 30},
		},
	}

	cfg.applyDefaults()

	if !cfg.RTSPSources[0].ProbeDirty {
		t.Fatalf("expected unprobed RTSP source to be marked dirty")
	}
	if cfg.RTSPSources[1].ProbeDirty {
		t.Fatalf("expected previously probed RTSP source to stay clean")
	}
}

func TestApplyDefaultsMarksUnprobedDeviceAssignmentDirty(t *testing.T) {
	cfg := &Config{
		DeviceAssignments: []DeviceAssignment{
			{MatchKey: "usb-1"},
			{MatchKey: "usb-2", ProbePixelFormat: "mjpeg", ProbeSize: "1920x1080", ProbeFPS: 30},
		},
	}

	cfg.applyDefaults()

	if len(cfg.DeviceAssignments[0].DirtyReasons) == 0 || cfg.DeviceAssignments[0].DirtyReasons[0] != "probe" {
		t.Fatalf("expected unprobed device assignment to be marked dirty, got %v", cfg.DeviceAssignments[0].DirtyReasons)
	}
	if len(cfg.DeviceAssignments[1].DirtyReasons) != 0 {
		t.Fatalf("expected previously probed device assignment to stay clean, got %v", cfg.DeviceAssignments[1].DirtyReasons)
	}
}

func TestApplyDefaultsSetsMonitoringOnForLegacyConfig(t *testing.T) {
	cfg := &Config{
		DeviceAssignments: []DeviceAssignment{{MatchKey: "usb-1"}},
		RTSPSources:       []RTSPSource{{RTSPURL: "rtsp://192.168.1.10:8554/live"}},
	}

	cfg.applyDefaults()

	if cfg.DeviceAssignments[0].On == nil || !*cfg.DeviceAssignments[0].On {
		t.Fatalf("expected legacy USB assignment to default on=true, got %#v", cfg.DeviceAssignments[0].On)
	}
	if cfg.RTSPSources[0].On == nil || !*cfg.RTSPSources[0].On {
		t.Fatalf("expected legacy RTSP source to default on=true, got %#v", cfg.RTSPSources[0].On)
	}
}

func TestApplyDefaultsAddsLoopbackUnicastDestination(t *testing.T) {
	cfg := &Config{
		Unicast: UnicastConfig{
			Enabled:      true,
			Destinations: []UnicastDestination{{Address: "192.0.2.44", Enabled: true}},
		},
	}

	cfg.applyDefaults()

	if len(cfg.Unicast.Destinations) != 2 {
		t.Fatalf("expected loopback destination to be added, got %#v", cfg.Unicast.Destinations)
	}
	loopback := cfg.Unicast.Destinations[1]
	if loopback.Address != PreviewLoopbackAddress || !loopback.Enabled {
		t.Fatalf("expected enabled loopback destination, got %#v", loopback)
	}
}

func TestApplyDefaultsReenablesDisabledLoopbackUnicastDestination(t *testing.T) {
	cfg := &Config{
		Unicast: UnicastConfig{
			Enabled:      true,
			Destinations: []UnicastDestination{{Address: "127.0.0.1", Enabled: false}},
		},
	}

	cfg.applyDefaults()

	if len(cfg.Unicast.Destinations) != 1 || !cfg.Unicast.Destinations[0].Enabled {
		t.Fatalf("expected saved loopback destination to be re-enabled, got %#v", cfg.Unicast.Destinations)
	}
}

func TestSerializeIncludesMonitoringOnFlag(t *testing.T) {
	cfg := &Config{
		Multicast: MulticastConfig{IP: "239.255.0.1", StartPort: 9001},
		Unicast:   UnicastConfig{StartPort: 9001},
		DeviceAssignments: []DeviceAssignment{{
			MatchKey:   "usb-1",
			Name:       "USB",
			ShortID:    "C1",
			OutputPort: 9001,
			On:         boolPtr(false),
		}},
		RTSPSources: []RTSPSource{{
			SourceID:   "rtsp-1",
			Name:       "RTSP",
			Enabled:    true,
			On:         boolPtr(false),
			RTSPURL:    "rtsp://192.168.1.11:8554/live",
			OutputPort: 9005,
			Transport:  "tcp",
		}},
	}

	serialized := cfg.serialize()

	if !strings.Contains(serialized, "    on = false") {
		t.Fatalf("expected serialized config to contain on = false, got:\n%s", serialized)
	}
	if !strings.Contains(serialized, "    enabled = true\n    on = false") {
		t.Fatalf("expected RTSP enabled/on semantics in serialized config, got:\n%s", serialized)
	}
}

func TestUnicastTeeOutputSkipsDisabledAndBlankDestinations(t *testing.T) {
	cfg := &UnicastConfig{
		Destinations: []UnicastDestination{
			{Address: " 127.0.0.1 ", Enabled: true},
			{Address: "192.0.2.44", Enabled: false},
			{Address: "   ", Enabled: true},
		},
	}

	got := cfg.TeeOutput(9001)
	want := "[f=mpegts:onfail=ignore]udp://127.0.0.1:9001?pkt_size=1316"
	if got != want {
		t.Fatalf("TeeOutput() = %q, want %q", got, want)
	}
}

func TestUnicastTeeOutputAlwaysIncludesPreviewLoopback(t *testing.T) {
	cfg := &UnicastConfig{
		Destinations: []UnicastDestination{
			{Address: "192.0.2.44", Enabled: true},
			{Address: "localhost", Enabled: true},
		},
	}

	got := cfg.TeeOutput(9001)
	want := "[f=mpegts:onfail=ignore]udp://127.0.0.1:9001?pkt_size=1316|[f=mpegts:onfail=ignore]udp://192.0.2.44:9001?pkt_size=1316"
	if got != want {
		t.Fatalf("TeeOutput() = %q, want %q", got, want)
	}
}

func TestClearRestartDirtyReasonsRemovesRestartOnly(t *testing.T) {
	cfg := &Config{
		DeviceAssignments: []DeviceAssignment{{
			MatchKey:     "usb-1",
			DirtyReasons: []string{"probe", "restart"},
		}},
		RTSPSources: []RTSPSource{{
			SourceID:     "rtsp-1",
			DirtyReasons: []string{"restart"},
		}},
	}

	changed := cfg.ClearRestartDirtyReasons()
	if !changed {
		t.Fatalf("expected restart dirty reasons to be cleared")
	}
	if got := cfg.DeviceAssignments[0].DirtyReasons; len(got) != 1 || got[0] != "probe" {
		t.Fatalf("expected usb dirty reasons to preserve probe only, got %v", got)
	}
	if got := cfg.RTSPSources[0].DirtyReasons; len(got) != 0 {
		t.Fatalf("expected rtsp dirty reasons to be empty, got %v", got)
	}

	if cfg.ClearRestartDirtyReasons() {
		t.Fatalf("expected second clear to report no changes")
	}
}

func TestHTTPBridgeIsOffByDefault(t *testing.T) {
	// A file written before the setting existed.
	older, err := LoadConfigFromBytes([]byte("[cameras]\n    includeAll = true\n"))
	if err != nil {
		t.Fatalf("LoadConfigFromBytes(older) error = %v", err)
	}
	if older.Cameras.HTTPBridge {
		t.Fatal("httpBridge is on for a file that does not mention it")
	}

	shipped, err := LoadConfigFromBytes(defaultInstanceConfig)
	if err != nil {
		t.Fatalf("LoadConfigFromBytes(shipped) error = %v", err)
	}
	if shipped.Cameras.HTTPBridge {
		t.Fatal("httpBridge is on in the shipped configuration")
	}
	if !strings.Contains(string(defaultInstanceConfig), "httpBridge = false") {
		t.Fatal("shipped configuration does not show the httpBridge setting")
	}
}

func TestHTTPBridgeSurvivesSerialization(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		cfg := &Config{
			Multicast: MulticastConfig{IP: "239.255.0.1", StartPort: 9001},
			Unicast:   UnicastConfig{StartPort: 9001},
			Cameras:   CamerasSettings{IncludeAll: true, HTTPBridge: enabled},
		}
		reloaded, err := LoadConfigFromBytes([]byte(cfg.serialize()))
		if err != nil {
			t.Fatalf("LoadConfigFromBytes() error = %v", err)
		}
		if reloaded.Cameras.HTTPBridge != enabled || !reloaded.Cameras.IncludeAll {
			t.Fatalf("round trip of httpBridge=%t gave %+v", enabled, reloaded.Cameras)
		}
	}
}

func TestApplyDefaultsRenamesDuplicateShortIDs(t *testing.T) {
	cfg := &Config{
		DeviceAssignments: []DeviceAssignment{
			{MatchKey: "usb-1", ShortID: "C1"},
			{MatchKey: "usb-2", ShortID: "c1"},
			{MatchKey: "usb-3", ShortID: "C1-2"}, // already taken: the first rename must skip it
			{MatchKey: "usb-4"},                  // no short ID: left for the inventory to assign
		},
		RTSPSources: []RTSPSource{
			{SourceID: "rtsp-1", RTSPURL: "rtsp://a/x", Codec: "h264", ShortID: "C1"},
			{SourceID: "rtsp-2", RTSPURL: "rtsp://a/y", Codec: "h264", ShortID: "R1"},
		},
	}

	cfg.applyDefaults()

	got := []string{
		cfg.DeviceAssignments[0].ShortID, cfg.DeviceAssignments[1].ShortID, cfg.DeviceAssignments[2].ShortID,
		cfg.DeviceAssignments[3].ShortID, cfg.RTSPSources[0].ShortID, cfg.RTSPSources[1].ShortID,
	}
	want := []string{"C1", "c1-3", "C1-2", "", "C1-4", "R1"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("short IDs = %q, want %q", got, want)
		}
	}

	// Loading again changes nothing: the result is stable.
	cfg.applyDefaults()
	for i, id := range []string{cfg.DeviceAssignments[0].ShortID, cfg.DeviceAssignments[1].ShortID, cfg.DeviceAssignments[2].ShortID, cfg.DeviceAssignments[3].ShortID, cfg.RTSPSources[0].ShortID, cfg.RTSPSources[1].ShortID} {
		if id != want[i] {
			t.Fatalf("second load changed short IDs: got %q at %d, want %q", id, i, want[i])
		}
	}
}
