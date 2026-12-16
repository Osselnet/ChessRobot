package robot

import (
	"fmt"
	"math"
)

// JointLimits describes the allowed range (degrees) of each joint.
//
// ShoulderMin is a mechanical limit of the uStepper arm, not a software choice:
// the main gear must never point below 10 deg above the horizontal, otherwise
// the parallelogram links of the arm skew (uStepper Robot Arm Rev 4 kinematics,
// "Physical Limitations").
type JointLimits struct {
	BaseMin, BaseMax         float64
	ShoulderMin, ShoulderMax float64
	ElbowMin, ElbowMax       float64
	// ElbowUp selects the "elbow up" IK solution (true) or "elbow down" (false).
	ElbowUp bool
}

// ArmConfig holds the physical configuration of the ustepperArm.
type ArmConfig struct {
	// Board origin in robot coordinate space (mm): the a1 corner of the board.
	// Robot (0,0) is the base rotation axis, so a board placed symmetrically in
	// front of the arm has a negative origin X.
	BoardOriginX float64
	BoardOriginY float64

	// Square size in mm.
	SquareSize float64

	// Home position (mm, Cartesian tool-tip target).
	HomeX float64
	HomeY float64
	HomeZ float64

	// Z positions of the tool tip above the board surface (mm).
	ZTravel float64
	ZPick   float64
	ZPlace  float64

	// Marlin feedrate in axis units (joint degrees) per minute.
	Feedrate float64

	// Axes to home, e.g. "XYZ".
	HomeAxes string

	// Gripper servo.
	ServoIndex      int
	ServoOpenAngle  int
	ServoCloseAngle int

	// Joint limits (degrees).
	Limits JointLimits

	// Captured-piece tray. Pieces removed from the board are stacked here, in
	// absolute robot coordinates (mm). TrayColumns wraps to the next row after
	// that many pieces.
	TrayX       float64
	TrayY       float64
	TrayStepX   float64
	TrayStepY   float64
	TrayColumns int
	TrayZ       float64
}

// DefaultConfig returns the arm configuration of the reference cell: a 240 mm
// board (30 mm squares) centred in front of the arm's base, with the base 130 mm
// behind the board's near edge and the captured-piece tray beside the board.
//
// The layout follows from the reach envelope of the Rev 4 (see DefaultDimensions):
// the shoulder axis is 73 mm up and 47 mm off the base axis, and the 182/188 mm
// links reach 370 mm from the shoulder, so a target is reachable when it lies
// between roughly 90 mm and 410 mm from the base rotation axis while the shoulder
// stays at least 10 deg above the horizontal. The squares of this board sit
// 146..370 mm from the base axis, which keeps every one of them inside that
// envelope with margin. A 45 mm tournament board (360 mm across) does not fit:
// its far corners are 548 mm from the base axis, well past the arm's reach.
func DefaultConfig() ArmConfig {
	return ArmConfig{
		BoardOriginX:    -120.0,
		BoardOriginY:    130.0,
		SquareSize:      30.0,
		HomeX:           230.0,
		HomeY:           60.0,
		HomeZ:           150.0,
		ZTravel:         100.0,
		ZPick:           5.0,
		ZPlace:          5.0,
		Feedrate:        1800,
		HomeAxes:        "XYZ",
		ServoIndex:      0,
		ServoOpenAngle:  0,
		ServoCloseAngle: 90,
		Limits: JointLimits{
			BaseMin:     5,
			BaseMax:     145,
			ShoulderMin: 10,
			ShoulderMax: 140,
			ElbowMin:    -165,
			ElbowMax:    0,
			ElbowUp:     true,
		},
		TrayX:       170,
		TrayY:       130,
		TrayStepX:   24,
		TrayStepY:   24,
		TrayColumns: 6,
		TrayZ:       5,
	}
}

// Point represents a 3D point in space (mm).
type Point struct {
	X float64
	Y float64
	Z float64
}

// Kinematics handles the inverse/forward kinematics for the robot arm.
type Kinematics struct {
	config ArmConfig
}

// NewKinematics creates a new kinematics calculator.
func NewKinematics(config ArmConfig) *Kinematics {
	return &Kinematics{config: config}
}

// SquareToXY converts chess square coordinates (file, rank) to physical X,Y in mm.
func (k *Kinematics) SquareToXY(file, rank int) (float64, float64) {
	x := k.config.BoardOriginX + float64(file)*k.config.SquareSize + k.config.SquareSize/2
	y := k.config.BoardOriginY + float64(rank)*k.config.SquareSize + k.config.SquareSize/2
	return x, y
}

// GetPickPoint returns the 3D point for picking up a piece at a square.
func (k *Kinematics) GetPickPoint(file, rank int) Point {
	x, y := k.SquareToXY(file, rank)
	return Point{X: x, Y: y, Z: k.config.ZPick}
}

// GetPlacePoint returns the 3D point for placing a piece at a square.
func (k *Kinematics) GetPlacePoint(file, rank int) Point {
	x, y := k.SquareToXY(file, rank)
	return Point{X: x, Y: y, Z: k.config.ZPlace}
}

// GetTravelPoint returns the safe travel height point above a square.
func (k *Kinematics) GetTravelPoint(file, rank int) Point {
	x, y := k.SquareToXY(file, rank)
	return Point{X: x, Y: y, Z: k.config.ZTravel}
}

// GetHomePoint returns the home position.
func (k *Kinematics) GetHomePoint() Point {
	return Point{X: k.config.HomeX, Y: k.config.HomeY, Z: k.config.HomeZ}
}

// JointAngles holds the three joint angles of the arm in degrees.
//
//	Theta1 - base yaw about the vertical axis (0 deg points along +X).
//	Theta2 - shoulder pitch in the vertical plane (0 deg = horizontal).
//	Theta3 - elbow angle relative to the upper arm (0 deg = fully straight).
type JointAngles struct {
	Theta1 float64
	Theta2 float64
	Theta3 float64
}

// ArmDimensions holds the physical dimensions of the arm (mm).
//
// The field names follow the geometry of the uStepper Robot Arm Rev 4: a base
// rotation axis, a shoulder axis offset from it, a two-link arm and a tool.
type ArmDimensions struct {
	// BaseHeight is the height of the shoulder (gear) axis above the surface
	// the arm is mounted on: L2 = 73 mm on the Rev 4.
	BaseHeight float64
	// ShoulderOffset is the radial distance from the base rotation axis to the
	// shoulder axis: Lo = 47 mm. The arm cannot reach inside this radius.
	ShoulderOffset float64
	// UpperArm is the link from the shoulder axis to the elbow: Al = 182 mm.
	UpperArm float64
	// Forearm is the link from the elbow to the wrist: Au = 188 mm.
	Forearm float64
	// ToolOffset is how far the tool tip sits outwards from the wrist, along the
	// arm's radial direction (L1o = 40 mm with the stock uStepper gripper).
	ToolOffset float64
	// ToolDrop is how far the tool tip hangs below the wrist (the stock uStepper
	// gripper hangs 70 mm down, i.e. ToolDrop = 70).
	ToolDrop float64
}

// DefaultDimensions returns the dimensions of the uStepper Robot Arm Rev 4.
//
// The link lengths, the shoulder height and the shoulder offset are the
// constants published in the arm's kinematics note
// (Documents/ustepperArmKinematics.pdf, Table 1.1); they are cross-checked
// against the STL package (main gear pitch diameter 65.4 mm with a GT2-20T
// pinion gives the documented 5.1:1 reduction) and the bill of materials
// (15 mm tubes of 225/155 mm for the links).
//
// The tool offsets are zero here because the chess gripper is not built yet:
// they are a property of the end effector, not of the arm. Measure them once
// the gripper is fitted and set arm_dimensions.tool_offset_mm / tool_drop_mm.
func DefaultDimensions() ArmDimensions {
	return ArmDimensions{
		BaseHeight:     73.0,  // L2
		ShoulderOffset: 47.0,  // Lo
		UpperArm:       182.0, // Al
		Forearm:        188.0, // Au
		ToolOffset:     0.0,   // stock gripper: 40
		ToolDrop:       0.0,   // stock gripper: 70
	}
}

func clampUnit(v float64) float64 {
	if v > 1 {
		return 1
	}
	if v < -1 {
		return -1
	}
	return v
}

func wrap180(a float64) float64 {
	for a <= -180 {
		a += 360
	}
	for a > 180 {
		a -= 360
	}
	return a
}

// CalculateIK calculates the joint angles that put the tool tip on target.
//
// The arm is modelled as a 3R manipulator: a base yaw (Theta1) plus a planar 2R
// shoulder/elbow chain (Theta2, Theta3) whose shoulder axis sits
// dims.ShoulderOffset from the base rotation axis and dims.BaseHeight above the
// mounting plane. The tool tip is dims.ToolOffset further out and dims.ToolDrop
// below the wrist. The elbow solution is chosen by Limits.ElbowUp.
func (k *Kinematics) CalculateIK(target Point, dims ArmDimensions) (JointAngles, error) {
	l1, l2 := dims.UpperArm, dims.Forearm
	if l1 <= 0 || l2 <= 0 {
		return JointAngles{}, fmt.Errorf("invalid arm dimensions: upper=%.1f forearm=%.1f", l1, l2)
	}

	theta1 := math.Atan2(target.Y, target.X) * 180 / math.Pi

	// The chain is solved for the wrist, so undo the tool offsets and move the
	// origin from the base rotation axis onto the shoulder axis.
	r := math.Hypot(target.X, target.Y) - dims.ToolOffset - dims.ShoulderOffset
	z := target.Z + dims.ToolDrop - dims.BaseHeight
	d := math.Hypot(r, z)

	minReach := math.Abs(l1 - l2)
	maxReach := l1 + l2
	if d > maxReach {
		return JointAngles{}, fmt.Errorf("target out of reach: distance %.2f > max %.2f", d, maxReach)
	}
	if d < minReach {
		return JointAngles{}, fmt.Errorf("target too close: distance %.2f < min %.2f", d, minReach)
	}

	// Interior angle at the elbow (law of cosines).
	phi := math.Acos(clampUnit((l1*l1+l2*l2-d*d)/(2*l1*l2))) * 180 / math.Pi
	// Angle at the shoulder between the upper arm and the line to the target.
	beta := math.Acos(clampUnit((l1*l1+d*d-l2*l2)/(2*l1*d))) * 180 / math.Pi
	alpha := math.Atan2(z, r) * 180 / math.Pi

	var theta2, theta3 float64
	if k.config.Limits.ElbowUp {
		theta2 = alpha + beta
		theta3 = phi - 180
	} else {
		theta2 = alpha - beta
		theta3 = 180 - phi
	}

	return JointAngles{
		Theta1: wrap180(theta1),
		Theta2: wrap180(theta2),
		Theta3: wrap180(theta3),
	}, nil
}

// ForwardKinematics computes the Cartesian tool-tip position for joint angles.
// It is the exact inverse of CalculateIK.
func (k *Kinematics) ForwardKinematics(a JointAngles, dims ArmDimensions) Point {
	t1 := a.Theta1 * math.Pi / 180
	t2 := a.Theta2 * math.Pi / 180
	t3 := a.Theta3 * math.Pi / 180

	// Planar (radial, vertical) position of the wrist, then of the tool tip.
	er := dims.UpperArm * math.Cos(t2)
	ez := dims.UpperArm * math.Sin(t2)
	wr := dims.ShoulderOffset + er + dims.Forearm*math.Cos(t2+t3) + dims.ToolOffset
	wz := dims.BaseHeight + ez + dims.Forearm*math.Sin(t2+t3) - dims.ToolDrop

	return Point{
		X: wr * math.Cos(t1),
		Y: wr * math.Sin(t1),
		Z: wz,
	}
}

// ValidateAngles checks the computed joint angles against the configured limits.
func (k *Kinematics) ValidateAngles(a JointAngles) error {
	l := k.config.Limits
	if a.Theta1 < l.BaseMin || a.Theta1 > l.BaseMax {
		return fmt.Errorf("base angle %.2f deg out of range [%.0f, %.0f]", a.Theta1, l.BaseMin, l.BaseMax)
	}
	if a.Theta2 < l.ShoulderMin || a.Theta2 > l.ShoulderMax {
		return fmt.Errorf("shoulder angle %.2f deg out of range [%.0f, %.0f]", a.Theta2, l.ShoulderMin, l.ShoulderMax)
	}
	if a.Theta3 < l.ElbowMin || a.Theta3 > l.ElbowMax {
		return fmt.Errorf("elbow angle %.2f deg out of range [%.0f, %.0f]", a.Theta3, l.ElbowMin, l.ElbowMax)
	}
	return nil
}
