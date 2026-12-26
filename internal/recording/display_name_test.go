package recording

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/owlcms/video/internal/config"
	"github.com/owlcms/video/internal/httpServer"
	"github.com/owlcms/video/internal/state"
)

func TestFilesUseRegistrationNameAndStatusUsesDisplayName(t *testing.T) {
	oldVideoDir, oldNoVideo, oldCameras := config.GetVideoDir(), config.NoVideo, config.GetCameraConfigs()
	oldSession := state.CurrentSession
	t.Cleanup(func() {
		config.SetVideoDir(oldVideoDir)
		config.NoVideo = oldNoVideo
		config.SetCameraConfigs(oldCameras)
		state.CurrentSession = oldSession
	})
	videoDir := t.TempDir()
	config.SetVideoDir(videoDir)
	config.NoVideo = true
	config.SetCameraConfigs([]config.CameraConfiguration{{}})
	state.CurrentSession = "M_1"

	if err := StartRecording("SMITH, Katherine", "SMITH, Kate", "SNATCH", 1); err != nil {
		t.Fatal(err)
	}
	if err := StopRecordingAndTrim(0); err != nil {
		t.Fatal(err)
	}

	files, err := filepath.Glob(filepath.Join(videoDir, "M_1", "*.mp4"))
	if err != nil || len(files) != 1 || !strings.Contains(files[0], "_SMITH,_Katherine_SNATCH_attempt1_Camera1.mp4") {
		t.Fatalf("unexpected files %v %v", files, err)
	}
	if _, err := os.Stat(filepath.Join(videoDir, "M_1", "display_names.json")); err != nil {
		t.Fatal(err)
	}

	for _, expected := range []string{"Recording: SMITH, Kate - ", "Trimming videos for SMITH, Kate -- ", "Reloading..."} {
		msg := <-httpServer.StatusChan
		if !strings.HasPrefix(msg.Text, expected) || msg.AthleteName != "SMITH, Katherine" || msg.DisplayName != "SMITH, Kate" {
			t.Fatalf("expected %q, got %+v", expected, msg)
		}
		if len(msg.Cameras) > 0 && msg.Cameras[0].DisplayName != "SMITH, Kate" {
			t.Fatalf("unexpected camera %+v", msg.Cameras[0])
		}
	}
}
