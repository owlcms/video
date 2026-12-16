package cameras

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/owlcms/video/internal/config"
	camerascfg "github.com/owlcms/video/internal/config/cameras"
	ffmpegcfg "github.com/owlcms/video/internal/config/ffmpeg"
	"github.com/owlcms/video/internal/recording"
)

// shippedFFmpegConfig loads the embedded ffmpeg.toml, as installed for users.
func shippedFFmpegConfig(t *testing.T) *ffmpegcfg.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg.toml")
	if err := ffmpegcfg.ExtractDefaultConfigTo(path); err != nil {
		t.Fatalf("ExtractDefaultConfigTo() error = %v", err)
	}
	cfg, err := ffmpegcfg.LoadConfigFromFile(path)
	if err != nil {
		t.Fatalf("LoadConfigFromFile() error = %v", err)
	}
	return cfg
}

func buildLiveSpecForTest(t *testing.T, ffmpegConfiguration *ffmpegcfg.Config, destinations ...string) streamCommandSpec {
	t.Helper()
	previousCamerasConfig := camerasConfig
	previousFFmpegConfig := ffmpegConfig
	previousFFmpegPath := config.GetFFmpegPath()
	t.Cleanup(func() {
		camerasConfig = previousCamerasConfig
		ffmpegConfig = previousFFmpegConfig
		config.SetFFmpegPath(previousFFmpegPath)
	})

	unicast := camerascfg.UnicastConfig{Enabled: true}
	for _, address := range destinations {
		unicast.Destinations = append(unicast.Destinations, camerascfg.UnicastDestination{Address: address, Enabled: true})
	}
	camerasConfig = &camerascfg.Config{Unicast: unicast}
	ffmpegConfig = ffmpegConfiguration
	config.SetFFmpegPath("ffmpeg")

	stream := &cameraStream{
		camera: recording.DetectedCamera{Format: "avfoundation", PixFmt: "uyvy422", Device: "0", Size: "1920x1080", Fps: 30},
		port:   9001,
	}
	spec, err := buildStreamCommandSpec(stream, streamOutputLive)
	if err != nil {
		t.Fatalf("buildStreamCommandSpec() error = %v", err)
	}
	return spec
}

// The tee muxer ignores outer -f and -mpegts_flags, so with several
// destinations the flags must sit inside every tee output.
func TestTeeOutputsCarryMPEGTSFlags(t *testing.T) {
	const flags = "mpegts_flags=+resend_headers+initial_discontinuity"
	spec := buildLiveSpecForTest(t, shippedFFmpegConfig(t), "192.0.2.44", "192.0.2.45")
	joined := strings.Join(spec.args, " ")

	if !strings.Contains(joined, "-f tee") {
		t.Fatalf("args = %q, want tee output", joined)
	}
	// Without it, macOS cameras stop at once with duplicate timestamps.
	if !strings.Contains(joined, "-fps_mode vfr -f tee") {
		t.Fatalf("args = %q, want variable frame rate for the tee", joined)
	}
	for _, outer := range []string{"-mpegts_flags", "-f mpegts"} {
		if strings.Contains(joined, outer) {
			t.Fatalf("args = %q, do not want outer %q with tee", joined, outer)
		}
	}
	legs := strings.Split(spec.args[len(spec.args)-1], "|")
	if len(legs) != 3 {
		t.Fatalf("tee outputs = %q, want loopback and two destinations", legs)
	}
	for _, leg := range legs {
		if !strings.HasPrefix(leg, "[f=mpegts:"+flags+":onfail=ignore]udp://") {
			t.Fatalf("tee output %q does not carry %s", leg, flags)
		}
	}
}

func TestSingleOutputKeepsOuterMPEGTSFlags(t *testing.T) {
	spec := buildLiveSpecForTest(t, shippedFFmpegConfig(t))
	joined := strings.Join(spec.args, " ")

	if strings.Contains(joined, "-f tee") || strings.Contains(joined, "-fps_mode") {
		t.Fatalf("args = %q, do not want tee or a frame rate mode for a single output", joined)
	}
	if !strings.Contains(joined, "-f mpegts -mpegts_flags +resend_headers+initial_discontinuity") {
		t.Fatalf("args = %q, want outer MPEG-TS flags", joined)
	}
	if got := spec.args[len(spec.args)-1]; got != "udp://127.0.0.1:9001?pkt_size=1316" {
		t.Fatalf("output = %q, want the plain preview URL", got)
	}
}

func TestSplitTeeMuxerFlags(t *testing.T) {
	rest, flags := splitTeeMuxerFlags("-an -f mpegts -mpegts_flags +resend_headers -foo bar")
	if rest != "-an -foo bar" || flags != "+resend_headers" {
		t.Fatalf("splitTeeMuxerFlags() = %q, %q", rest, flags)
	}
	rest, flags = splitTeeMuxerFlags("-f mpegts")
	if rest != "" || flags != "" {
		t.Fatalf("splitTeeMuxerFlags() = %q, %q, want empty", rest, flags)
	}
}
