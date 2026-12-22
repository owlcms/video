package recording

import (
	"slices"
	"testing"
)

func TestAVFoundationInputArgs(t *testing.T) {
	tests := []struct {
		name string
		cam  DetectedCamera
		want []string
	}{
		{
			name: "unique ID",
			cam:  DetectedCamera{DeviceName: "Logitech Webcam C930e  [uid:0x1142000046d0843] [serial:078E2D2E]", Device: "2"},
			want: []string{"-video_device_id", "uid:0x1142000046d0843", "-i", ":none"},
		},
		{
			name: "name",
			cam:  DetectedCamera{DeviceName: "UVC Camera", Device: "1"},
			want: []string{"-i", "UVC Camera:none"},
		},
		{
			name: "index",
			cam:  DetectedCamera{DeviceName: "Cam: Main", Device: "1"},
			want: []string{"-i", "1:none"},
		},
	}
	for _, test := range tests {
		if got := AVFoundationInputArgs(test.cam); !slices.Equal(got, test.want) {
			t.Errorf("%s: AVFoundationInputArgs() = %q, want %q", test.name, got, test.want)
		}
	}
}
