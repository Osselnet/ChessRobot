#!/bin/bash
# Setup script for the ChessRobot HTTP Server

set -e

echo "=== ChessRobot HTTP Server Setup ==="
echo ""

# Check Go installation
if ! command -v go &> /dev/null; then
    echo "ERROR: Go is not installed. Please install Go 1.22+ from https://go.dev/dl/"
    exit 1
fi

echo "Go version: $(go version)"
echo ""

# Build the project
echo "Building server..."
mkdir -p build
go build -o build/chessrobot-server ./cmd/server/
echo "✓ Build complete: build/chessrobot-server"
echo ""

# Check if config exists
if [ ! -f config.json ]; then
    echo "Creating default config.json..."
    cat > config.json << 'EOF'
{
  "server": {
    "host": "0.0.0.0",
    "port": 8080
  },
  "serial": {
    "port": "/dev/ttyUSB0",
    "baud_rate": 115200,
    "timeout_ms": 15000
  },
  "marlin": {
    "handshake": true,
    "use_checksums": false,
    "home_axes": "XYZ",
    "feedrate_units_min": 1800
  },
  "robot": {
    "board_origin_x_mm": 50.0,
    "board_origin_y_mm": 50.0,
    "square_size_mm": 45.0,
    "home": {
      "x_mm": 0.0,
      "y_mm": 0.0,
      "z_mm": 100.0
    },
    "z_travel_mm": 80.0,
    "z_pick_mm": 5.0,
    "z_place_mm": 10.0,
    "travel_speed_mm_s": 100,
    "pick_speed_mm_s": 50,
    "tray": {
      "x_mm": 460.0,
      "y_mm": 50.0,
      "step_x_mm": 24.0,
      "step_y_mm": 24.0,
      "columns": 6,
      "z_mm": 10.0
    }
  },
  "arm_dimensions": {
    "base_height_mm": 30.0,
    "upper_arm_mm": 150.0,
    "forearm_mm": 150.0
  },
  "stepper": {
    "steps_per_rev": 200,
    "microsteps": 16,
    "max_speed_rpm": 300
  },
  "servo": {
    "index": 0,
    "open_angle_deg": 0,
    "close_angle_deg": 90,
    "speed_ms": 500
  },
  "joints": {
    "base":     { "axis": "X", "min_deg": -180.0, "max_deg": 180.0, "home_deg": 0.0,   "steps_per_deg": 8.8889, "invert": false },
    "shoulder": { "axis": "Y", "min_deg": 0.0,    "max_deg": 180.0, "home_deg": 90.0,  "steps_per_deg": 8.8889, "invert": false },
    "elbow":    { "axis": "Z", "min_deg": -160.0, "max_deg": 0.0,   "home_deg": 0.0,   "steps_per_deg": 8.8889, "invert": false },
    "elbow_up": true
  },
  "engine": {
    "enabled": true,
    "path": "",
    "threads": 2,
    "hash": 128,
    "multipv": 1,
    "skill_level": 20,
    "uci_elo": 0,
    "movetime_ms": 1000,
    "depth": 0
  },
  "camera": {
    "enabled": true,
    "device": "",
    "input_format": "auto",
    "width": 1280,
    "height": 720,
    "fps": 15,
    "ffmpeg_path": "",
    "mock": false
  },
  "vision": {
    "enabled": true,
    "url": "",
    "auto_start": true,
    "python": "",
    "script": "vision/service.py",
    "port": 8756,
    "model": "yolov8n.pt",
    "weights": "",
    "confidence": 0.25,
    "imgsz": 640,
    "epochs": 100,
    "dataset_dir": "datasets/pieces",
    "calibration": {
      "corners": [[0, 0], [0, 0], [0, 0], [0, 0]]
    }
  }
}
EOF
    echo "✓ config.json created"
else
    echo "✓ config.json exists"
fi
echo ""

# Check whether Stockfish is available (optional)
if command -v stockfish &> /dev/null; then
    echo "✓ Stockfish found: $(command -v stockfish)"
else
    echo "! Stockfish not found in PATH — engine endpoints will answer 503."
    echo "  Install it (apt install stockfish / brew install stockfish) or set engine.path."
fi
echo ""

# Check whether ffmpeg (USB camera capture) and ultralytics (YOLOv8) are present
if command -v ffmpeg &> /dev/null; then
    echo "✓ ffmpeg found: $(command -v ffmpeg)"
else
    echo "! ffmpeg not found — camera capture disabled (mock frames are used)."
    echo "  Install it (apt install ffmpeg / brew install ffmpeg) or set camera.ffmpeg_path."
fi
if python3 -c "import ultralytics" 2> /dev/null; then
    echo "✓ ultralytics found — YOLOv8-nano piece recognition available"
else
    echo "! ultralytics not found — vision endpoints will answer 503."
    echo "  Install it: python3 -m pip install -r vision/requirements.txt"
fi
echo ""

echo "=== Setup Complete ==="
echo ""
echo "Usage:"
echo "  ./build/chessrobot-server --dry-run --http :8080          # No hardware"
echo "  ./build/chessrobot-server --port /dev/ttyUSB0 --http :8080 # Connected robot"
echo ""
echo "Then open http://localhost:8080/ and watch the API."
echo ""
