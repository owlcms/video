package cameras

import (
	"strings"
	"testing"

	"github.com/owlcms/video/internal/config"
	camerascfg "github.com/owlcms/video/internal/config/cameras"
	"github.com/owlcms/video/internal/recording"
)

func buildLiveSpecWithBridgeForTest(t *testing.T, bridgeURL string, mode streamOutputMode, unicast bool, destinations ...string) streamCommandSpec {
	t.Helper()
	previousCamerasConfig := camerasConfig
	previousFFmpegConfig := ffmpegConfig
	previousFFmpegPath := config.GetFFmpegPath()
	t.Cleanup(func() {
		camerasConfig = previousCamerasConfig
		ffmpegConfig = previousFFmpegConfig
		config.SetFFmpegPath(previousFFmpegPath)
	})

	configuration := camerascfg.UnicastConfig{Enabled: unicast}
	for _, address := range destinations {
		configuration.Destinations = append(configuration.Destinations, camerascfg.UnicastDestination{Address: address, Enabled: true})
	}
	camerasConfig = &camerascfg.Config{Unicast: configuration, Multicast: camerascfg.MulticastConfig{IP: "239.255.0.1", StartPort: 9001}}
	ffmpegConfig = shippedFFmpegConfig(t)
	config.SetFFmpegPath("ffmpeg")

	stream := &cameraStream{
		camera: recording.DetectedCamera{Format: "avfoundation", PixFmt: "uyvy422", Device: "0", Size: "1920x1080", Fps: 30},
		port:   9001,
	}
	spec, err := buildStreamCommandSpecWithBridge(stream, mode, bridgeURL)
	if err != nil {
		t.Fatalf("buildStreamCommandSpecWithBridge() error = %v", err)
	}
	return spec
}

const testBridgeURL = "udp://127.0.0.1:51842?pkt_size=1316"

// Even a local-only unicast stream needs tee when the bridge is on, and the
// private leg carries the same muxer options as every other output.
func TestBridgeAddsExactlyOneTeeOutput(t *testing.T) {
	const flags = "mpegts_flags=+resend_headers+initial_discontinuity"
	for _, destinations := range [][]string{nil, {"192.0.2.44"}, {"192.0.2.44", "192.0.2.45"}} {
		spec := buildLiveSpecWithBridgeForTest(t, testBridgeURL, streamOutputLive, true, destinations...)
		joined := strings.Join(spec.args, " ")
		if !strings.Contains(joined, "-f tee") || strings.Contains(joined, "-mpegts_flags") {
			t.Fatalf("args = %q, want tee with flags inside the outputs", joined)
		}
		legs := strings.Split(spec.args[len(spec.args)-1], "|")
		if len(legs) != len(destinations)+2 {
			t.Fatalf("destinations %v: tee outputs = %q, want %d", destinations, legs, len(destinations)+2)
		}
		last := legs[len(legs)-1]
		if last != "[f=mpegts:"+flags+":onfail=ignore]"+testBridgeURL {
			t.Fatalf("bridge output = %q", last)
		}
		for _, leg := range legs {
			if !strings.HasPrefix(leg, "[f=mpegts:"+flags+":onfail=ignore]udp://") {
				t.Fatalf("output %q lacks the muxer flags", leg)
			}
		}
		if strings.Contains(spec.udpDest, "51842") {
			t.Fatalf("udpDest = %q must not reveal the private bridge address", spec.udpDest)
		}
	}
}

func TestBridgeIsIgnoredForProbesAndMulticast(t *testing.T) {
	probe := buildLiveSpecWithBridgeForTest(t, testBridgeURL, streamOutputProbeNull, true)
	if strings.Contains(strings.Join(probe.args, " "), "51842") {
		t.Fatalf("probe args = %q, do not want the bridge", probe.args)
	}
	multicast := buildLiveSpecWithBridgeForTest(t, testBridgeURL, streamOutputLive, false)
	if strings.Contains(strings.Join(multicast.args, " "), "51842") || strings.Contains(strings.Join(multicast.args, " "), "tee") {
		t.Fatalf("multicast args = %q, do not want the bridge", multicast.args)
	}
}

func TestDisabledBridgeLeavesSingleOutputUnchanged(t *testing.T) {
	withBridge := buildLiveSpecWithBridgeForTest(t, "", streamOutputLive, true)
	plain := buildLiveSpecForTest(t, shippedFFmpegConfig(t))
	if strings.Join(withBridge.args, " ") != strings.Join(plain.args, " ") {
		t.Fatalf("args differ without a bridge:\n%q\n%q", withBridge.args, plain.args)
	}
}
