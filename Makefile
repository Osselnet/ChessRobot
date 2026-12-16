# ChessRobot HTTP Server

BINARY_NAME=chessrobot-server
BUILD_DIR=./build
CMD_DIR=./cmd/server
HTTP_ADDR?=:8080
SERIAL_PORT?=/dev/ttyUSB0
VISION_PY?=python3

.PHONY: all build clean fmt vet test run dry-run serve build-linux build-windows firmware firmware-marlin vision-setup vision-service vision-train

all: build

build:
	@mkdir -p $(BUILD_DIR)
	go build -o $(BUILD_DIR)/$(BINARY_NAME) $(CMD_DIR)
	@echo "Build complete: $(BUILD_DIR)/$(BINARY_NAME)"

clean:
	rm -rf $(BUILD_DIR)
	go clean

fmt:
	gofmt -w .

vet:
	go vet ./...

test:
	go test ./...

# Run against real hardware (serial port from SERIAL_PORT) and serve the API.
run: build
	$(BUILD_DIR)/$(BINARY_NAME) --port $(SERIAL_PORT) --baud 115200 --http $(HTTP_ADDR)

# Run without hardware but with a logical board (no engine if Stockfish absent).
dry-run: build
	$(BUILD_DIR)/$(BINARY_NAME) --dry-run --http $(HTTP_ADDR)

# Serve the API only (hardware on the default port from config.json).
serve: build
	$(BUILD_DIR)/$(BINARY_NAME) --http $(HTTP_ADDR)

# Cross compilation
build-linux:
	GOOS=linux GOARCH=arm GOARM=7 go build -o $(BUILD_DIR)/$(BINARY_NAME)-linux-arm $(CMD_DIR)

build-windows:
	GOOS=windows GOARCH=amd64 go build -o $(BUILD_DIR)/$(BINARY_NAME).exe $(CMD_DIR)

# Firmware is Marlin 2.1.x for the MKS Robin E3/E3D board.
# See firmware/marlin/README.md for the full procedure.
MARLIN_DIR ?= firmware/marlin/Marlin
MARLIN_ENV ?= mks_robin_e3

firmware: firmware-marlin

firmware-marlin:
	@echo "Building Marlin firmware for $(MARLIN_ENV)..."
	@echo "See firmware/marlin/README.md and firmware/marlin/Configuration_overlay.h"
	@test -d $(MARLIN_DIR) || { echo "Marlin checkout not found at $(MARLIN_DIR)."; echo "Clone it first: git clone --depth 1 -b 2.1.x https://github.com/MarlinFirmware/Marlin.git $(MARLIN_DIR)"; exit 1; }
	cd $(MARLIN_DIR) && pio run -e $(MARLIN_ENV)
	@echo "Result: $(MARLIN_DIR)/.pio/build/$(MARLIN_ENV)/Robin_e3.bin -> copy to SD card root and power-cycle."

# Vision: YOLOv8-nano piece recognition (see vision/README.md).
# The server starts the sidecar itself when vision.auto_start is set.
vision-setup:
	$(VISION_PY) -m pip install -r vision/requirements.txt

vision-service:
	$(VISION_PY) vision/service.py --port 8756 --dataset datasets/pieces

vision-train:
	$(VISION_PY) vision/train.py --data datasets/pieces/data.yaml --epochs 100
