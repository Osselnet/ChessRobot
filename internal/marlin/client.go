// Package marlin implements a minimal Marlin G-code client used to drive the
// chess robot arm (3 stepper joints + gripper servo) over a serial link.
//
// Marlin axis units are mapped 1:1 to joint degrees, so a G0 X.. Y.. Z..
// command moves the base, shoulder and elbow joints respectively.
package marlin

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/chessrobot/mcp-server/internal/serial"
)

// Client speaks the Marlin G-code protocol over a serial connection.
type Client struct {
	conn         *serial.Connection
	useChecksums bool
	lineNo       int
}

// NewClient creates a Marlin client. When useChecksums is true, outgoing lines
// are prefixed with a line number and suffixed with a NMEA-style XOR checksum.
func NewClient(conn *serial.Connection, useChecksums bool) *Client {
	return &Client{conn: conn, useChecksums: useChecksums}
}

// Command sends a G-code line and reads the response until Marlin reports
// "ok" or an error. The collected intermediate lines are returned.
func (c *Client) Command(cmd string) (string, error) {
	line := c.format(cmd)
	if err := c.conn.WriteLine(line); err != nil {
		return "", err
	}

	var resp []string
	for {
		l, err := c.conn.ReadLine()
		if err != nil {
			return strings.Join(resp, "\n"), err
		}
		up := strings.ToLower(strings.TrimSpace(l))
		switch {
		case strings.HasPrefix(up, "ok"):
			return strings.Join(resp, "\n"), nil
		case strings.HasPrefix(up, "error"), strings.HasPrefix(l, "!!"),
			strings.HasPrefix(up, "resend"):
			return strings.Join(resp, "\n"), fmt.Errorf("marlin: %s", strings.TrimSpace(l))
		default:
			resp = append(resp, strings.TrimSpace(l))
		}
	}
}

// Send transmits a command without waiting for a reply (e.g. M112).
func (c *Client) Send(cmd string) error {
	return c.conn.WriteLine(c.format(cmd))
}

// format optionally adds a line number and XOR checksum to a command.
func (c *Client) format(cmd string) string {
	if !c.useChecksums {
		return cmd
	}
	c.lineNo++
	line := fmt.Sprintf("N%d %s", c.lineNo, cmd)
	var sum byte
	for i := 0; i < len(line); i++ {
		sum ^= line[i]
	}
	return fmt.Sprintf("%s*%d", line, sum)
}

// FirmwareInfo queries firmware/version info (M115).
func (c *Client) FirmwareInfo() (string, error) { return c.Command("M115") }

// Home homes the given axes (e.g. "X Y Z"); an empty string homes all axes.
func (c *Client) Home(axes string) error {
	cmd := "G28"
	if strings.TrimSpace(axes) != "" {
		cmd = "G28 " + strings.Join(strings.Fields(axes), " ")
	}
	_, err := c.Command(cmd)
	return err
}

// MoveJoints moves the three joints (degrees) at the feedrate (units/minute).
func (c *Client) MoveJoints(j1, j2, j3, feed float64) error {
	_, err := c.Command(fmt.Sprintf("G0 X%.3f Y%.3f Z%.3f F%.0f", j1, j2, j3, feed))
	return err
}

// WaitForMoves blocks until all buffered moves have finished (M400).
func (c *Client) WaitForMoves() error {
	_, err := c.Command("M400")
	return err
}

// SetServo sets a servo angle in degrees (M280).
func (c *Client) SetServo(index, angle int) error {
	_, err := c.Command(fmt.Sprintf("M280 P%d S%d", index, angle))
	return err
}

// GetPosition returns the current axis positions (M114).
func (c *Client) GetPosition() (float64, float64, float64, error) {
	resp, err := c.Command("M114")
	if err != nil {
		return 0, 0, 0, err
	}
	return ParsePosition(resp)
}

var (
	reX = regexp.MustCompile(`X:([-+]?[0-9]*\.?[0-9]+)`)
	reY = regexp.MustCompile(`Y:([-+]?[0-9]*\.?[0-9]+)`)
	reZ = regexp.MustCompile(`Z:([-+]?[0-9]*\.?[0-9]+)`)
)

// ParsePosition extracts X/Y/Z values from an M114 response such as
// "X:10.00 Y:20.00 Z:30.00 E:0.00 Count X: ...".
func ParsePosition(resp string) (float64, float64, float64, error) {
	x, err := matchFloat(reX, resp)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("no X value in %q", resp)
	}
	y, err := matchFloat(reY, resp)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("no Y value in %q", resp)
	}
	z, err := matchFloat(reZ, resp)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("no Z value in %q", resp)
	}
	return x, y, z, nil
}

func matchFloat(re *regexp.Regexp, s string) (float64, error) {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("not found")
	}
	return strconv.ParseFloat(m[1], 64)
}

// GetEndstops returns the endstop state (M119).
func (c *Client) GetEndstops() (string, error) { return c.Command("M119") }

// EmergencyStop issues M112 and does not wait for a reply.
func (c *Client) EmergencyStop() error { return c.Send("M112") }

// Conn exposes the underlying serial connection.
func (c *Client) Conn() *serial.Connection { return c.conn }
