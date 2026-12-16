package camera

import (
	"bytes"
	"image/jpeg"
	"strings"
	"testing"
)

func TestMockGrabReturnsJPEG(t *testing.T) {
	c := New(Config{Mock: true, Width: 320, Height: 240})
	if !c.Mock() {
		t.Fatal("expected mock mode")
	}
	if !c.Available() {
		t.Fatal("mock camera must be available")
	}
	frame, err := c.Grab()
	if err != nil {
		t.Fatalf("grab: %v", err)
	}
	if !bytes.HasPrefix(frame, []byte{0xFF, 0xD8}) {
		t.Fatalf("frame is not a JPEG: % x", frame[:4])
	}
	img, err := jpeg.Decode(bytes.NewReader(frame))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 320 || b.Dy() != 240 {
		t.Errorf("size = %dx%d, want 320x240", b.Dx(), b.Dy())
	}
}

func TestStatus(t *testing.T) {
	st := New(Config{Mock: true}).Status()
	if !st.Available || !st.Mock {
		t.Errorf("status = %+v", st)
	}
	if st.Width == 0 || st.Height == 0 {
		t.Errorf("missing resolution: %+v", st)
	}
}

func TestEmptyDeviceIsMock(t *testing.T) {
	if !New(Config{}).Mock() {
		t.Error("an empty device should select mock mode")
	}
}

func TestFFmpegArgsDShowDevice(t *testing.T) {
	c := New(Config{Device: "USB Camera", InputFormat: "dshow", Width: 640, Height: 480})
	args := c.ffmpegArgs()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "video=USB Camera") {
		t.Errorf("args = %v", args)
	}
	// exec.Command does not use a shell, so a quoted device name would be
	// passed literally and ffmpeg would not find the device.
	if strings.Contains(joined, `"`) {
		t.Errorf("dshow device must not contain quotes for direct exec: %v", args)
	}
	if !strings.Contains(joined, "640x480") {
		t.Errorf("args missing resolution: %v", args)
	}
}
