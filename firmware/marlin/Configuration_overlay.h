/**
 * Marlin 2.1.x configuration overlay for the MKS Robin E3/E3D chess robot arm
 * ============================================================================
 *
 * This file is NOT a drop-in Configuration.h. It lists the exact defines to
 * change relative to a stock Marlin 2.1.x Configuration.h / Configuration_adv.h
 * for the uStepper chess arm. Apply each block to the matching section of your
 * Marlin configuration.
 *
 * Board : Makerbase MKS Robin E3 / E3D (STM32F103RCT6)
 * Env   : pio run -e mks_robin_e3   -> .pio/build/mks_robin_e3/Robin_e3.bin
 *
 * Axis map: X = base yaw, Y = shoulder pitch, Z = elbow. 1 unit = 1 degree.
 * Gripper servo on SERVO0_PIN (PA3), driven with M280 P0 S<deg>.
 */

// ---------------------------------------------------------------------------
// Configuration.h
// ---------------------------------------------------------------------------

// --- Motherboard / serial -------------------------------------------------
#define MOTHERBOARD BOARD_MKS_ROBIN_E3D   // use BOARD_MKS_ROBIN_E3 for the E3
#define SERIAL_PORT 1                     // onboard CH340 USB-serial
#define BAUDRATE 115200

// --- No heating on a robot arm: disable thermal protection -----------------
#define TEMP_SENSOR_0 0                   // no hotend thermistor
#define TEMP_SENSOR_BED 0                 // no bed thermistor
#define EXTRUDERS 1                       // keep one logical extruder (E axis = spare stepper)
// In the temperature settings section, comment out:
//   #define THERMAL_PROTECTION_HOTENDS
//   #define THERMAL_PROTECTION_BED
//   #define PREVENT_COLD_EXTRUSION
//   #define PREVENT_LENGTHY_EXTRUDE
//
// NOTE: some Marlin releases run a sanity check that rejects TEMP_SENSOR_0 0.
// If `pio run` errors on that check, keep the stock `#define TEMP_SENSOR_0 1`
// and simply leave the thermal-protection defines above commented out — with
// no heater connected Marlin will read a garbage temperature but never act on
// it, because thermal protection and cold-extrusion prevention are disabled.

// --- Steps per unit = steps per DEGREE for the three joints ----------------
// steps_per_deg = steps_per_rev * microsteps * gear_ratio / 360
// Example: 200-step motor, 1/16 microstepping, 1:1 gearing -> 8.8889 deg steps.
#define DEFAULT_AXIS_STEPS_PER_UNIT { 8.8889, 8.8889, 8.8889, 8.8889 }

// --- Motion limits (units = degrees, seconds) ------------------------------
#define DEFAULT_MAX_FEEDRATE          { 60, 60, 60, 60 }
#define DEFAULT_MAX_ACCELERATION      { 300, 300, 300, 300 }
#define DEFAULT_ACCELERATION          300
#define DEFAULT_TRAVEL_ACCELERATION   300

// --- Homing: one MIN endstop per joint ------------------------------------
#define USE_XMIN_PLUG
#define USE_YMIN_PLUG
#define USE_ZMIN_PLUG
// Comment out the unused plugs:
//   #define USE_XMAX_PLUG
//   #define USE_YMAX_PLUG
//   #define USE_ZMAX_PLUG
#define X_MIN_ENDSTOP_INVERTING true      // MKS Robin endstops are NC
#define Y_MIN_ENDSTOP_INVERTING true
#define Z_MIN_ENDSTOP_INVERTING true
#define X_HOME_DIR -1
#define Y_HOME_DIR -1
#define Z_HOME_DIR -1
#define HOMING_FEEDRATE_MM_M { (20*60), (20*60), (20*60), 0 }

// --- Software joint limits (degrees) --------------------------------------
#define MIN_SOFTWARE_ENDSTOPS
#define MAX_SOFTWARE_ENDSTOPS
#define X_MIN_POS -180
#define X_MAX_POS  180
#define Y_MIN_POS    0
#define Y_MAX_POS  180
#define Z_MIN_POS -160
#define Z_MAX_POS    0

// --- Direction: flip if a joint moves the wrong way -----------------------
// #define INVERT_X_DIR true
// #define INVERT_Y_DIR true
// #define INVERT_Z_DIR true

// --- Servo (gripper) -------------------------------------------------------
#define NUM_SERVOS 1
// SERVO0_PIN is already PA3 in pins_MKS_ROBIN_E3_common.h

// ---------------------------------------------------------------------------
// Configuration_adv.h
// ---------------------------------------------------------------------------

// --- Servo timing ----------------------------------------------------------
#define SERVO_DELAY { 300 }

// --- Stepper drivers: TMC2208 ---------------------------------------------
// Standalone (recommended, no UART wiring needed):
#define X_DRIVER_TYPE  TMC2208_STANDALONE
#define Y_DRIVER_TYPE  TMC2208_STANDALONE
#define Z_DRIVER_TYPE  TMC2208_STANDALONE
#define E0_DRIVER_TYPE TMC2208_STANDALONE
// UART alternative (pins are provided by the board file):
// #define X_DRIVER_TYPE  TMC2208
// #define Y_DRIVER_TYPE  TMC2208
// #define Z_DRIVER_TYPE  TMC2208
// #define E0_DRIVER_TYPE TMC2208

// --- Disable printer-only features ----------------------------------------
// #define FILAMENT_RUNOUT_SENSOR
// #define SENSORLESS_HOMING
// #define BED_LEVELING_* (any)
// #define PREVENT_COLD_EXTRUSION
// #define NO_MOTION_BEFORE_HOMING   // leave disabled so joints can be jogged
