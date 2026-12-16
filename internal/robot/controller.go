// Package robot drives the physical 3-joint arm through a Marlin G-code link.
//
// The controller holds no chess logic: callers pass board square indices
// (file 0..7 = a..h, rank 0..7 = 1..8) and the controller resolves them to
// joint motion through the kinematics model.
package robot

import (
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/chessrobot/mcp-server/internal/marlin"
)

// Controller drives the arm hardware.
//
// Its exported operations are serialised by an internal mutex, so the HTTP API
// (web clients) and the local HMI (display/buttons) can issue moves
// concurrently without interleaving G-code on the shared serial link.
type Controller struct {
	client *marlin.Client
	kin    *Kinematics
	config ArmConfig
	dims   ArmDimensions

	mu sync.Mutex // serialises access to the physical arm
}

// NewController creates a controller. client may be nil for dry-run operation,
// in which case motions are logged but nothing is sent to the hardware.
func NewController(client *marlin.Client, config ArmConfig, dims ArmDimensions) *Controller {
	return &Controller{
		client: client,
		kin:    NewKinematics(config),
		config: config,
		dims:   dims,
	}
}

// DryRun reports whether the controller has no serial link attached.
func (c *Controller) DryRun() bool { return c.client == nil }

// ReachEnvelope returns the radial band (mm from the base rotation axis) the
// configured arm covers: from the tightest fold of the two links out to the
// fully extended arm with its tool. It is an upper bound at the pick height and
// is reported by the API so an out-of-reach target is obvious before a move is
// attempted.
func (c *Controller) ReachEnvelope() (minMM, maxMM float64) {
	return c.dims.ShoulderOffset + math.Abs(c.dims.UpperArm-c.dims.Forearm),
		c.dims.ShoulderOffset + c.dims.UpperArm + c.dims.Forearm + c.dims.ToolOffset
}

// SquareName renders file/rank as algebraic notation (e.g. "e4").
func SquareName(file, rank int) string {
	return string(rune('a'+file)) + string(rune('1'+rank))
}

// MovePiece picks the piece on (fromFile,fromRank) and places it on
// (toFile,toRank): open gripper, approach, grip, lift, transfer, place, release.
func (c *Controller) MovePiece(fromFile, fromRank, toFile, toRank int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	log.Printf("robot: move %s -> %s", SquareName(fromFile, fromRank), SquareName(toFile, toRank))
	return c.pickAndPlace(fromFile, fromRank, c.kin.GetTravelPoint(toFile, toRank), c.kin.GetPlacePoint(toFile, toRank))
}

// MovePieceToPoint picks the piece on a square and drops it at an arbitrary
// Cartesian point (used for the captured-piece tray).
func (c *Controller) MovePieceToPoint(fromFile, fromRank int, target Point) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	log.Printf("robot: move %s -> point (%.1f, %.1f, %.1f)",
		SquareName(fromFile, fromRank), target.X, target.Y, target.Z)
	travel := target
	travel.Z = c.config.ZTravel
	return c.pickAndPlace(fromFile, fromRank, travel, target)
}

// pickAndPlace runs the shared pick, transfer and place primitive. The caller
// must hold c.mu.
func (c *Controller) pickAndPlace(fromFile, fromRank int, travelAbove, place Point) error {
	if err := c.setGrip(false); err != nil {
		return err
	}
	if err := c.moveToPoint("travel above source", c.kin.GetTravelPoint(fromFile, fromRank)); err != nil {
		return err
	}
	if err := c.moveToPoint("pick", c.kin.GetPickPoint(fromFile, fromRank)); err != nil {
		return err
	}
	if err := c.setGrip(true); err != nil {
		return err
	}
	if err := c.moveToPoint("lift", c.kin.GetTravelPoint(fromFile, fromRank)); err != nil {
		return err
	}
	if err := c.moveToPoint("travel above target", travelAbove); err != nil {
		return err
	}
	if err := c.moveToPoint("place", place); err != nil {
		return err
	}
	if err := c.setGrip(false); err != nil {
		return err
	}
	return c.moveToPoint("retreat", travelAbove)
}

// TrayPoint returns the drop point for the index-th captured piece.
func (c *Controller) TrayPoint(index int) Point {
	if index < 0 {
		index = 0
	}
	cols := c.config.TrayColumns
	if cols <= 0 {
		cols = 1
	}
	z := c.config.TrayZ
	if z == 0 {
		z = c.config.ZPlace
	}
	return Point{
		X: c.config.TrayX + float64(index%cols)*c.config.TrayStepX,
		Y: c.config.TrayY + float64(index/cols)*c.config.TrayStepY,
		Z: z,
	}
}

// MoveToSquare moves the wrist to the centre of a square at height z (mm).
func (c *Controller) MoveToSquare(file, rank int, z float64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	x, y := c.kin.SquareToXY(file, rank)
	return c.moveToPoint("move", Point{X: x, Y: y, Z: z})
}

// MoveToPoint moves the wrist to an absolute point.
func (c *Controller) MoveToPoint(p Point) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.moveToPoint("move", p)
}

// MoveToHome moves the wrist to the configured home point.
func (c *Controller) MoveToHome() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.moveToPoint("home", c.kin.GetHomePoint())
}

// moveToPoint solves IK for a Cartesian target, validates the joint limits and
// commands the arm with G0, blocking until the move completes (M400). The
// caller must hold c.mu.
//
// The three values are sent to the X, Y and Z axes as they are: the base yaw,
// the shoulder angle and the elbow angle of this model. That identity mapping is
// only correct for a firmware that drives one motor per joint. The real uStepper
// Robot Arm Rev 4 drives the elbow through a second gear on the shoulder axis
// (a parallelogram), so its motors take MB = Theta1, MS = Theta3 and
// ME = Theta2 + Theta3, each multiplied by the 5.1:1 belt reduction and offset by
// the home angles (45 deg shoulder, 142 deg elbow) - see "Summing Up" in
// Documents/ustepperArmKinematics.pdf. Apply that mapping here, or in the Marlin
// firmware, when the MKS Robin board is wired up.
func (c *Controller) moveToPoint(label string, p Point) error {
	angles, err := c.kin.CalculateIK(p, c.dims)
	if err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	if err := c.kin.ValidateAngles(angles); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}

	log.Printf("robot: %s -> (%.1f, %.1f, %.1f) mm, joints (%.1f, %.1f, %.1f) deg",
		label, p.X, p.Y, p.Z, angles.Theta1, angles.Theta2, angles.Theta3)

	if c.client == nil {
		return nil
	}
	if err := c.client.MoveJoints(angles.Theta1, angles.Theta2, angles.Theta3, c.config.Feedrate); err != nil {
		return fmt.Errorf("%s: %w", label, err)
	}
	return c.client.WaitForMoves()
}

// SetGrip drives the gripper servo: closed=true grips, false releases.
func (c *Controller) SetGrip(closed bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.setGrip(closed)
}

// setGrip is the lock-free implementation of SetGrip; the caller must hold c.mu.
func (c *Controller) setGrip(closed bool) error {
	if c.client == nil {
		return nil
	}
	angle := c.config.ServoOpenAngle
	if closed {
		angle = c.config.ServoCloseAngle
	}
	log.Printf("robot: gripper servo %d -> %d deg", c.config.ServoIndex, angle)
	return c.client.SetServo(c.config.ServoIndex, angle)
}

// GripPiece implements the "open"/"close" action strings.
func (c *Controller) GripPiece(action string) error {
	switch action {
	case "open":
		return c.SetGrip(false)
	case "close":
		return c.SetGrip(true)
	default:
		return fmt.Errorf("invalid grip action %q (must be 'open' or 'close')", action)
	}
}

// HomeRobot homes the configured axes with G28.
func (c *Controller) HomeRobot() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		log.Printf("robot: dry-run, skipping G28 %s", c.config.HomeAxes)
		return nil
	}
	log.Printf("robot: homing axes %s", c.config.HomeAxes)
	if err := c.client.Home(c.config.HomeAxes); err != nil {
		return err
	}
	return c.client.WaitForMoves()
}

// CalibrateRobot homes the arm and reports the endstop state afterwards.
func (c *Controller) CalibrateRobot() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		log.Printf("robot: dry-run, skipping calibration (homing %s)", c.config.HomeAxes)
		return nil
	}
	log.Printf("robot: calibration, homing axes %s", c.config.HomeAxes)
	if err := c.client.Home(c.config.HomeAxes); err != nil {
		return err
	}
	if err := c.client.WaitForMoves(); err != nil {
		return err
	}
	if es, err := c.client.GetEndstops(); err == nil {
		log.Printf("robot: endstops after homing:\n%s", es)
	}
	return nil
}

// GetStatus blocks on M400 and reports the resulting state.
func (c *Controller) GetStatus() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return "IDLE (dry-run)", nil
	}
	if err := c.client.WaitForMoves(); err != nil {
		return "", err
	}
	return "OK IDLE", nil
}

// GetPosition returns the joint angles (degrees) reported by M114. X, Y and Z
// correspond to the base, shoulder and elbow joints.
func (c *Controller) GetPosition() (float64, float64, float64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return 0, 0, 0, nil
	}
	return c.client.GetPosition()
}

// Endstops returns the raw M119 endstop report.
func (c *Controller) Endstops() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return "(dry-run)", nil
	}
	return c.client.GetEndstops()
}

// EmergencyStop issues M112 without waiting for a reply.
func (c *Controller) EmergencyStop() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return nil
	}
	log.Printf("robot: emergency stop (M112)")
	return c.client.EmergencyStop()
}

// WaitForMove waits for the current move to finish, bounded by timeout.
func (c *Controller) WaitForMove(timeout time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- c.client.WaitForMoves() }()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		return fmt.Errorf("timeout waiting for move to complete")
	}
}

// SendRaw sends an arbitrary G-code command and returns the response. It is
// used by the API for hardware bring-up and calibration.
func (c *Controller) SendRaw(cmd string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client == nil {
		return "(dry-run)", nil
	}
	return c.client.Command(cmd)
}
