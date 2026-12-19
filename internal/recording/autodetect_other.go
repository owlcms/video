//go:build !windows && !linux

package recording

func findSystemFFmpegPath(string) string {
	return ""
}

// detectGPUVendorsWindows is only used on Windows.
func detectGPUVendorsWindows(vendors map[string]bool) map[string]bool {
	return vendors
}
