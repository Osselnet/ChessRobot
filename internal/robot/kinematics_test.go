package robot

import (
	"fmt"
	"math"
	"testing"
)

const eps = 1e-6

func TestIKFKRoundTripElbowUp(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Limits.ElbowUp = true
	k := NewKinematics(cfg)
	dims := ArmDimensions{BaseHeight: 30, UpperArm: 150, Forearm: 150}

	targets := []Point{
		{150, 0, 30},
		{120, 60, 80},
		{100, -90, 100},
		{80, 80, 40},
	}
	for _, target := range targets {
		angles, err := k.CalculateIK(target, dims)
		if err != nil {
			t.Fatalf("IK(%+v) error: %v", target, err)
		}
		got := k.ForwardKinematics(angles, dims)
		if math.Abs(got.X-target.X) > 1e-6 || math.Abs(got.Y-target.Y) > 1e-6 || math.Abs(got.Z-target.Z) > 1e-6 {
			t.Errorf("round trip target %+v -> angles %+v -> %+v", target, angles, got)
		}
	}
}

func TestIKFKRoundTripElbowDown(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Limits.ElbowUp = false
	k := NewKinematics(cfg)
	dims := ArmDimensions{BaseHeight: 0, UpperArm: 100, Forearm: 100}

	target := Point{100, 0, 0}
	angles, err := k.CalculateIK(target, dims)
	if err != nil {
		t.Fatalf("IK error: %v", err)
	}
	got := k.ForwardKinematics(angles, dims)
	if math.Abs(got.X-target.X) > 1e-6 || math.Abs(got.Y-target.Y) > 1e-6 || math.Abs(got.Z-target.Z) > 1e-6 {
		t.Errorf("round trip target %+v -> angles %+v -> %+v", target, angles, got)
	}
}

func TestIKKnownConfiguration(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Limits.ElbowUp = true
	k := NewKinematics(cfg)
	dims := ArmDimensions{BaseHeight: 0, UpperArm: 100, Forearm: 100}

	angles, err := k.CalculateIK(Point{100, 0, 0}, dims)
	if err != nil {
		t.Fatalf("IK error: %v", err)
	}
	if math.Abs(angles.Theta1-0) > eps {
		t.Errorf("Theta1 = %v, want 0", angles.Theta1)
	}
	if math.Abs(angles.Theta2-60) > eps {
		t.Errorf("Theta2 = %v, want 60", angles.Theta2)
	}
	if math.Abs(angles.Theta3-(-120)) > eps {
		t.Errorf("Theta3 = %v, want -120", angles.Theta3)
	}
}

func TestIKOutOfReach(t *testing.T) {
	k := NewKinematics(DefaultConfig())

	dims := ArmDimensions{BaseHeight: 0, UpperArm: 100, Forearm: 100}
	if _, err := k.CalculateIK(Point{1000, 0, 0}, dims); err == nil {
		t.Fatal("expected out-of-reach error")
	}

	// With unequal links the arm cannot fold past |L1-L2|; a target inside the
	// inner boundary must be rejected.
	uneven := ArmDimensions{BaseHeight: 0, UpperArm: 100, Forearm: 50}
	if _, err := k.CalculateIK(Point{10, 0, 0}, uneven); err == nil {
		t.Fatal("expected too-close error")
	}
}

func TestValidateAngles(t *testing.T) {
	k := NewKinematics(DefaultConfig())

	if err := k.ValidateAngles(JointAngles{Theta1: 60, Theta2: 90, Theta3: -90}); err != nil {
		t.Fatalf("valid angles rejected: %v", err)
	}
	if err := k.ValidateAngles(JointAngles{Theta1: 200, Theta2: 90, Theta3: -90}); err == nil {
		t.Fatal("expected base limit error")
	}
	if err := k.ValidateAngles(JointAngles{Theta1: 60, Theta2: 200, Theta3: -90}); err == nil {
		t.Fatal("expected shoulder limit error")
	}
	// The shoulder floor of 10 deg is mechanical: below it the parallelogram
	// links of the uStepper arm skew.
	if err := k.ValidateAngles(JointAngles{Theta1: 60, Theta2: 5, Theta3: -90}); err == nil {
		t.Fatal("expected the shoulder to reject angles under its 10 deg floor")
	}
	if err := k.ValidateAngles(JointAngles{Theta1: 60, Theta2: 90, Theta3: 30}); err == nil {
		t.Fatal("expected elbow limit error")
	}
}

// TestDefaultDimensionsArmRev4 pins the measured constants of the uStepper Robot
// Arm Rev 4 (kinematics note, Table 1.1). The default board layout is derived
// from them, so changing one of these invalidates that layout.
func TestDefaultDimensionsArmRev4(t *testing.T) {
	d := DefaultDimensions()
	cases := []struct {
		name string
		got  float64
		want float64
	}{
		{"BaseHeight (L2)", d.BaseHeight, 73},
		{"ShoulderOffset (Lo)", d.ShoulderOffset, 47},
		{"UpperArm (Al)", d.UpperArm, 182},
		{"Forearm (Au)", d.Forearm, 188},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
}

// TestIKFKRoundTripWithOffsets exercises the round trip with the full Rev 4
// geometry: a shoulder offset plus tool offsets, as with the stock gripper.
func TestIKFKRoundTripWithOffsets(t *testing.T) {
	k := NewKinematics(DefaultConfig())
	dims := DefaultDimensions()
	dims.ToolOffset = 40 // stock gripper: tip 40 mm outwards, 70 mm below the wrist
	dims.ToolDrop = 70

	targets := []Point{
		{260, 0, 5},
		{150, -120, 60},
		{-200, 150, 100},
		{300, 200, 5},
	}
	for _, target := range targets {
		angles, err := k.CalculateIK(target, dims)
		if err != nil {
			t.Fatalf("IK(%+v) error: %v", target, err)
		}
		got := k.ForwardKinematics(angles, dims)
		if math.Abs(got.X-target.X) > 1e-6 || math.Abs(got.Y-target.Y) > 1e-6 || math.Abs(got.Z-target.Z) > 1e-6 {
			t.Errorf("round trip target %+v -> angles %+v -> %+v", target, angles, got)
		}
	}
}

// TestBoardLayoutReachable is the regression test for the "travel above target:
// target out of reach" failures: every square of the reference board, every tray
// slot and the home position must solve and pass the joint limits.
func TestBoardLayoutReachable(t *testing.T) {
	cfg := DefaultConfig()
	dims := DefaultDimensions()
	kin := NewKinematics(cfg)
	ctrl := NewController(nil, cfg, dims)

	type target struct {
		name string
		pt   Point
	}
	var targets []target
	for f := 0; f < 8; f++ {
		for r := 0; r < 8; r++ {
			name := SquareName(f, r)
			targets = append(targets,
				target{name + " travel", kin.GetTravelPoint(f, r)},
				target{name + " pick", kin.GetPickPoint(f, r)},
				target{name + " place", kin.GetPlacePoint(f, r)},
			)
		}
	}
	for i := 0; i < 18; i++ {
		drop := ctrl.TrayPoint(i)
		travel := drop
		travel.Z = cfg.ZTravel
		targets = append(targets,
			target{fmt.Sprintf("tray %d travel", i), travel},
			target{fmt.Sprintf("tray %d", i), drop},
		)
	}
	targets = append(targets, target{"home", kin.GetHomePoint()})

	for _, tg := range targets {
		angles, err := kin.CalculateIK(tg.pt, dims)
		if err != nil {
			t.Errorf("%s at (%.1f, %.1f, %.1f): %v", tg.name, tg.pt.X, tg.pt.Y, tg.pt.Z, err)
			continue
		}
		if err := kin.ValidateAngles(angles); err != nil {
			t.Errorf("%s at (%.1f, %.1f, %.1f): %v", tg.name, tg.pt.X, tg.pt.Y, tg.pt.Z, err)
		}
	}
}

// TestBoardSizeLimit documents why the reference board uses 30 mm squares: the
// arm cannot cover a 45 mm tournament board, whose far corner is 548 mm from the
// base rotation axis against a 370 mm link reach.
func TestBoardSizeLimit(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SquareSize = 45
	cfg.BoardOriginX = 50
	cfg.BoardOriginY = 50
	kin := NewKinematics(cfg)

	if _, err := kin.CalculateIK(kin.GetPickPoint(7, 7), DefaultDimensions()); err == nil {
		t.Fatal("expected the 45 mm board's far corner to be out of reach")
	}
}

// TestReachEnvelope checks the band reported by /api/robot/status.
func TestReachEnvelope(t *testing.T) {
	ctrl := NewController(nil, DefaultConfig(), DefaultDimensions())

	minMM, maxMM := ctrl.ReachEnvelope()
	if minMM != 53 { // shoulder offset 47 + |182-188|
		t.Errorf("minimum reach = %v, want 53", minMM)
	}
	if maxMM != 417 { // 47 + 182 + 188
		t.Errorf("maximum reach = %v, want 417", maxMM)
	}
}

func TestSquareToXY(t *testing.T) {
	cfg := DefaultConfig()
	cfg.BoardOriginX = 50
	cfg.BoardOriginY = 50
	cfg.SquareSize = 40
	k := NewKinematics(cfg)

	x, y := k.SquareToXY(0, 0)
	if x != 70 || y != 70 {
		t.Errorf("SquareToXY(0,0) = (%v, %v), want (70, 70)", x, y)
	}
	x, y = k.SquareToXY(7, 7)
	if x != 50+7*40+20 || y != 50+7*40+20 {
		t.Errorf("SquareToXY(7,7) = (%v, %v)", x, y)
	}
}
