package httpServer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/owlcms/video/internal/camerabridge"
)

// TestCameraBridgeWithRealFFmpeg joins a generated 8 Mbps H.264 test pattern in
// the middle of the stream, as a browser would. It needs a real ffmpeg and
// ffprobe, so it only runs when OWLCMS_FFMPEG_DIR names the directory holding
// them:
//
//	OWLCMS_FFMPEG_DIR=/path/to/ffmpeg/bin go test -run RealFFmpeg ./internal/httpServer
func TestCameraBridgeWithRealFFmpeg(t *testing.T) {
	dir := os.Getenv("OWLCMS_FFMPEG_DIR")
	if dir == "" {
		t.Skip("OWLCMS_FFMPEG_DIR is not set")
	}
	ffmpeg := filepath.Join(dir, "ffmpeg")
	ffprobe := filepath.Join(dir, "ffprobe")

	registry, server := useCameraBridge(t, camerabridge.Options{}, ModuleAvailability{Cameras: true})
	feed, err := registry.Open(camerabridge.Source{ShortID: "C1", OutputPort: 9001}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()

	const flags = "mpegts_flags=+resend_headers+initial_discontinuity"
	tee := fmt.Sprintf("[f=mpegts:%[1]s:onfail=ignore]udp://127.0.0.1:%[3]d?pkt_size=1316|[f=mpegts:%[1]s:onfail=ignore]udp://127.0.0.1:%[2]d?pkt_size=1316",
		flags, feed.Port(), freePort(t))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-re",
		"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=30",
		"-c:v", "libx264", "-preset", "veryfast", "-b:v", "8M", "-maxrate", "8M", "-bufsize", "8M",
		"-g", "60", "-keyint_min", "60", "-an", "-map", "0:v", "-f", "tee", tee)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	time.Sleep(2500 * time.Millisecond) // join in the middle of a GOP, after several keyframes

	response, err := http.Get(server.URL + "/api/cameras/stream/C1")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	out := filepath.Join(t.TempDir(), "viewer.ts")
	file, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	buffer := make([]byte, 64*1024)
	var total int64
	for time.Since(start) < 6*time.Second {
		n, err := response.Body.Read(buffer)
		file.Write(buffer[:n])
		total += int64(n)
		if err != nil {
			if err != io.EOF {
				t.Fatalf("stream ended early after %v: %v", time.Since(start), err)
			}
			t.Fatalf("stream hit EOF after %v", time.Since(start))
		}
	}
	file.Close()
	t.Logf("viewer received %d bytes in 6 s (%.1f Mbps)", total, float64(total)*8/6/1e6)

	probe := func(args ...string) string {
		output, err := exec.Command(ffprobe, append([]string{"-v", "quiet"}, args...)...).Output()
		if err != nil {
			t.Fatalf("ffprobe %v: %v\n%s", args, err, output)
		}
		// ffprobe repeats the stream once for the program that contains it.
		first, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
		return strings.TrimSpace(first)
	}
	if codec := probe("-select_streams", "v:0", "-show_entries", "stream=codec_name,width,height", "-of", "csv=p=0", out); codec != "h264,1920,1080" {
		t.Fatalf("viewer stream = %q, want h264,1920,1080", codec)
	}
	frames, _ := strconv.Atoi(probe("-select_streams", "v:0", "-count_frames", "-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", out))
	if frames < 100 {
		t.Fatalf("decoded %d frames in 6 s, want about 180", frames)
	}
	t.Logf("decoded %d frames", frames)
	counters := feed.Counters()
	t.Logf("feed counters: %+v", counters)
	if counters.Gaps != 0 || counters.Invalid != 0 || counters.Overflows != 0 {
		t.Fatalf("counters = %+v, want no gaps, invalid datagrams or overflows on loopback", counters)
	}
}
