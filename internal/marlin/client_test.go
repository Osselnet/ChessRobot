package marlin

import (
	"testing"
)

func TestFormatPlain(t *testing.T) {
	c := NewClient(nil, false)
	if got := c.format("G28"); got != "G28" {
		t.Fatalf("format = %q, want %q", got, "G28")
	}
}

func TestFormatChecksum(t *testing.T) {
	c := NewClient(nil, true)
	if got := c.format("M115"); got != "N1 M115*39" {
		t.Fatalf("format = %q, want %q", got, "N1 M115*39")
	}
	if got := c.format("G28"); got != "N2 G28*17" {
		t.Fatalf("second format = %q, want %q", got, "N2 G28*17")
	}
}

func TestParsePosition(t *testing.T) {
	x, y, z, err := ParsePosition("X:10.25 Y:-3.50 Z:120.00 E:0.00 Count X: 100 Y: 0 Z: 0")
	if err != nil {
		t.Fatalf("ParsePosition returned error: %v", err)
	}
	if x != 10.25 || y != -3.50 || z != 120.00 {
		t.Fatalf("ParsePosition = (%v, %v, %v), want (10.25, -3.5, 120)", x, y, z)
	}
}

func TestParsePositionInvalid(t *testing.T) {
	if _, _, _, err := ParsePosition("no numbers here"); err == nil {
		t.Fatal("expected error for invalid response")
	}
}
