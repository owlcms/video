//go:build windows

package recording

import "testing"

func TestGPUVendorFromHardwareID(t *testing.T) {
	for id, want := range map[string]string{
		`PCI\VEN_8086&DEV_46AA&CC_0300`: "intel",
		`PCI\VEN_10DE&DEV_2684`:         "nvidia",
		`pci\ven_1002&dev_73bf`:         "amd",
		`ROOT\BasicDisplay`:             "",
	} {
		if got := gpuVendorFromHardwareID(id); got != want {
			t.Errorf("gpuVendorFromHardwareID(%q) = %q, want %q", id, got, want)
		}
	}
}
