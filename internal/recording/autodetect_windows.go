//go:build windows

package recording

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/owlcms/video/internal/logging"
	"golang.org/x/sys/windows"
)

func findSystemFFmpegPath(currentPath string) string {
	currentPath = canonicalExecutablePath(currentPath)
	candidates := make([]string, 0, 2)
	if lookPath, err := exec.LookPath("ffmpeg.exe"); err == nil {
		candidates = append(candidates, lookPath)
	}
	if lookPath, err := exec.LookPath("ffmpeg"); err == nil {
		candidates = append(candidates, lookPath)
	}

	seen := make(map[string]struct{})
	for _, candidate := range candidates {
		canonical := canonicalExecutablePath(candidate)
		if canonical == "" || canonical == currentPath {
			continue
		}
		if _, exists := seen[canonical]; exists {
			continue
		}
		seen[canonical] = struct{}{}
		if _, err := os.Stat(canonical); err == nil && isSupportedSystemFFmpeg(canonical) {
			return canonical
		}
	}

	return ""
}

func canonicalExecutablePath(path string) string {
	if strings.TrimSpace(path) == "" {
		return ""
	}
	if !strings.ContainsRune(path, os.PathSeparator) && !strings.ContainsRune(path, '/') {
		if lookPath, err := exec.LookPath(path); err == nil {
			path = lookPath
		}
	}
	if absPath, err := filepath.Abs(path); err == nil {
		path = absPath
	}
	if resolvedPath, err := filepath.EvalSymlinks(path); err == nil {
		path = resolvedPath
	}
	return filepath.Clean(path)
}

// displayAdapterClass is the Windows device setup class for display adapters.
var displayAdapterClass = windows.GUID{Data1: 0x4d36e968, Data2: 0xe325, Data3: 0x11ce, Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}

// detectGPUVendorsWindows lists the display adapters that are present, using the
// Windows device list (SetupAPI). This needs no external program and no
// administrator rights.
func detectGPUVendorsWindows(vendors map[string]bool) map[string]bool {
	devices, err := windows.SetupDiGetClassDevsEx(&displayAdapterClass, "", 0, windows.DIGCF_PRESENT, 0, "")
	if err != nil {
		logging.WarningLogger.Printf("Could not list display adapters: %v", err)
		return vendors
	}
	defer devices.Close()

	for i := 0; ; i++ {
		device, err := devices.EnumDeviceInfo(i)
		if errors.Is(err, windows.ERROR_NO_MORE_ITEMS) {
			return vendors
		}
		if err != nil {
			logging.WarningLogger.Printf("Could not list display adapters: %v", err)
			return vendors
		}

		property, err := devices.DeviceRegistryProperty(device, windows.SPDRP_HARDWAREID)
		if err != nil {
			logging.WarningLogger.Printf("Could not read a display adapter hardware ID: %v", err)
			continue
		}
		ids, _ := property.([]string)
		for _, id := range ids {
			if vendor := gpuVendorFromHardwareID(id); vendor != "" && !vendors[vendor] {
				logging.InfoLogger.Printf("%s GPU detected (%s)", strings.ToUpper(vendor), id)
				vendors[vendor] = true
			}
		}
	}
}

// gpuVendorFromHardwareID maps the PCI vendor number in a hardware ID to the
// vendor names used by gpuVendors in ffmpeg.toml.
func gpuVendorFromHardwareID(id string) string {
	id = strings.ToUpper(id)
	switch {
	case strings.Contains(id, "VEN_8086"):
		return "intel"
	case strings.Contains(id, "VEN_10DE"):
		return "nvidia"
	case strings.Contains(id, "VEN_1002"):
		return "amd"
	}
	return ""
}
