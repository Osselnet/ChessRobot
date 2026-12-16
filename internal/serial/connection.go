package serial

import (
	"bufio"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// Port defines the interface for serial communication.
type Port interface {
	Write(data []byte) (int, error)
	Read(buf []byte) (int, error)
	Close() error
}

// Config holds serial connection configuration.
type Config struct {
	PortName string
	BaudRate int
	Timeout  time.Duration
}

// Connection is a line-oriented serial connection to a Marlin board.
//
// It only transports raw text lines; the G-code/Marlin protocol lives in the
// internal/marlin package. A background goroutine reads complete lines so that
// reads can be bounded by a timeout even on blocking serial ports.
type Connection struct {
	port    Port
	mu      sync.Mutex // serializes writes
	timeout time.Duration

	lines chan string
	errs  chan error
	done  chan struct{}
	once  sync.Once
}

// NewConnection opens a serial connection to the board.
func NewConnection(cfg Config) (*Connection, error) {
	port, err := openPort(cfg.PortName, cfg.BaudRate)
	if err != nil {
		return nil, fmt.Errorf("failed to open serial port %s: %w", cfg.PortName, err)
	}

	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}

	c := &Connection{
		port:    port,
		timeout: timeout,
		lines:   make(chan string, 256),
		errs:    make(chan error, 1),
		done:    make(chan struct{}),
	}
	go c.readLoop()

	log.Printf("Serial connection opened: %s @ %d baud", cfg.PortName, cfg.BaudRate)
	return c, nil
}

// readLoop continuously reads newline-terminated lines from the port.
func (c *Connection) readLoop() {
	reader := bufio.NewReader(c.port)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			select {
			case c.lines <- trimmed:
			case <-c.done:
				return
			}
		}
		if err != nil {
			select {
			case c.errs <- err:
			default:
			}
			return
		}
	}
}

// WriteLine writes a single command line terminated with '\n'.
func (c *Connection) WriteLine(line string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, err := c.port.Write([]byte(line + "\n")); err != nil {
		return fmt.Errorf("write error: %w", err)
	}
	log.Printf(">> %s", line)
	return nil
}

// ReadLine returns the next received line or an error on timeout/disconnect.
func (c *Connection) ReadLine() (string, error) {
	select {
	case line := <-c.lines:
		log.Printf("<< %s", line)
		return line, nil
	case err := <-c.errs:
		return "", fmt.Errorf("serial read error: %w", err)
	case <-time.After(c.timeout):
		return "", fmt.Errorf("timeout waiting for response")
	}
}

// Flush drains any pending lines received from the board.
func (c *Connection) Flush() {
	for {
		select {
		case <-c.lines:
		default:
			return
		}
	}
}

// Close closes the serial connection.
func (c *Connection) Close() error {
	var err error
	c.once.Do(func() {
		close(c.done)
		err = c.port.Close()
	})
	return err
}
