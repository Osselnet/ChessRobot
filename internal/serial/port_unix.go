//go:build !windows
// +build !windows

package serial

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
)

// serialPort wraps os.File for basic serial communication.
type serialPort struct {
	file *os.File
}

// openPort opens a serial port.
//
// On Linux: /dev/ttyUSB0, /dev/ttyACM0
// On macOS: /dev/cu.usbserial-*, /dev/cu.usbmodem*
//
// The port is configured best-effort with `stty` before opening so that the
// requested baud rate and raw 8N1 line settings are applied.
func openPort(portName string, baudRate int) (Port, error) {
	if baudRate == 0 {
		baudRate = 115200
	}

	_ = exec.Command("stty", "-F", portName,
		strconv.Itoa(baudRate), "raw", "-echo").Run()

	file, err := os.OpenFile(portName, os.O_RDWR, os.ModeDevice)
	if err != nil {
		return nil, fmt.Errorf("cannot open port %s: %w", portName, err)
	}

	return &serialPort{file: file}, nil
}

func (p *serialPort) Write(data []byte) (int, error) {
	return p.file.Write(data)
}

func (p *serialPort) Read(buf []byte) (int, error) {
	return p.file.Read(buf)
}

func (p *serialPort) Close() error {
	return p.file.Close()
}
