package recording

import (
	"os/exec"

	"github.com/owlcms/video/internal/jobutil"
	"github.com/owlcms/video/internal/logging"
)

// startTracked starts a capture that must not outlive this program.
func startTracked(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := jobutil.Assign(cmd); err != nil {
		logging.ErrorLogger.Printf("Failed to assign ffmpeg to job control: %v", err)
	}
	return nil
}

// waitTracked waits for a capture started by startTracked.
func waitTracked(cmd *exec.Cmd) error {
	err := cmd.Wait()
	if releaseErr := jobutil.Release(cmd); releaseErr != nil {
		logging.WarningLogger.Printf("Failed to release ffmpeg from job control: %v", releaseErr)
	}
	return err
}
