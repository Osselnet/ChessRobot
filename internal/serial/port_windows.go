//go:build windows
// +build windows

package serial

import (
	"fmt"
	"os"
	"os/exec"
)

// serialPort wraps os.File for basic serial communication on Windows.
type serialPort struct {
	file *os.File
}

// openPort opens a serial port on Windows (COM1, COM2, ...).
//
// Before opening, the port is configured best-effort with the built-in `mode`
// command so the CH340/CP210x USB-serial bridge runs at the requested baud
// rate. Opening a COM port as a plain file otherwise inherits whatever line
// settings the OS last used.
func openPort(portName string, baudRate int) (Port, error) {
	if baudRate == 0 {
		baudRate = 115200
	}

	_ = exec.Command("mode",
		fmt.Sprintf("%s: BAUD=%d PARITY=n DATA=8 STOP=1", portName, baudRate)).Run()

	file, err := os.OpenFile(portName, os.O_RDWR, 0)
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
