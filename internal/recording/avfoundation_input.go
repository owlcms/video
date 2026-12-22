package recording

import "strings"

// AVFoundationInputArgs returns the ffmpeg arguments that open a camera, from
// the device selection up to and including "-i".
//
// AVFoundation indices are reassigned whenever a device is opened or released,
// so a camera opened by index can turn out to be another one. The unique ID,
// when the device list provides it, always designates the same camera. Without
// it, the name is used, and the index only when the name cannot be.
func AVFoundationInputArgs(cam DetectedCamera) []string {
	if id, ok := AVFoundationDeviceID(cam); ok {
		return []string{"-video_device_id", id, "-i", ":none"}
	}
	if name, ok := AVFoundationInputName(cam); ok {
		return []string{"-i", name + ":none"}
	}
	return []string{"-i", cam.Device + ":none"}
}

// AVFoundationDeviceID returns the value for ffmpeg's -video_device_id option.
// Only the OS-reported name is used: the match key is lower-cased.
func AVFoundationDeviceID(cam DetectedCamera) (string, bool) {
	match := avfoundationUIDRe.FindStringSubmatch(strings.TrimSpace(cam.DeviceName))
	if match == nil {
		return "", false
	}
	return avfoundationUIDKeyPrefix + match[1], true
}
