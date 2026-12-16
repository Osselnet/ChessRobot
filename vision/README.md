# ChessRobot Vision Sidecar (YOLOv8-nano)

Small Python service that runs **YOLOv8-nano** for the chess robot: it detects
the pieces on the physical board and trains the model on your own photos.

The Go server starts it automatically (see `internal/vision/sidecar.go`) and
talks to it over JSON/HTTP (`internal/vision/client.go`). The service starts
even without `ultralytics` installed — `/health` then reports `ready: false` and
`/detect` answers `503`, so the rest of the robot keeps working.

## Install

```bash
python -m pip install -r vision/requirements.txt
```

This installs `ultralytics` (PyTorch, YOLOv8) and `pillow`.

## Run

The server starts it for you (`vision.auto_start: true`, default). To run it
manually:

```bash
python vision/service.py --host 127.0.0.1 --port 8756 \
  --model yolov8n.pt --imgsz 640 --epochs 100 --dataset datasets/pieces
# add --weights runs/detect/pieces/weights/best.pt to serve trained weights
```

Then point the server at it:

```bash
./build/chessrobot-server --vision-url http://127.0.0.1:8756
```

## Dataset layout (YOLO)

```
datasets/pieces/
  data.yaml
  images/train/*.jpg      images/val/*.jpg
  labels/train/*.txt      labels/val/*.txt
```

Each label line is `class cx cy w h` with normalised coordinates. The twelve
classes (order fixed by `data.yaml`) are:

```
white_pawn white_rook white_knight white_bishop white_queen white_king
black_pawn black_rook black_knight black_bishop black_queen black_king
```

The Go side also accepts the short form `wP`, `wR`, `wN`, `wB`, `wQ`, `wK`,
`bP`, `bR`, `bN`, `bB`, `bQ`, `bK`, so you may label with either convention.

## Collecting samples

Samples are added at runtime; the sidecar writes the image and the YOLO label
file and refreshes `data.yaml`:

```bash
# Grab the current camera frame, label it in your UI and store it:
curl -s -XPOST localhost:8080/api/vision/dataset/sample \
  -H 'Content-Type: application/json' \
  -d '{"image":"<base64 jpeg>","split":"train","boxes":[
        {"class":"white_pawn","box":{"x1":120,"y1":340,"x2":180,"y2":400}}]}'
```

`GET /api/vision/dataset` reports how many images and instances of each class
are stored, so you can see when there is enough data to train.

## Training

Either through the running server:

```bash
curl -s -XPOST localhost:8080/api/vision/train \
  -H 'Content-Type: application/json' \
  -d '{"epochs":100,"imgsz":640,"batch":8}'
curl -s 'localhost:8080/api/vision/train/status?id=<job id>'
```

or directly:

```bash
python vision/train.py --data datasets/pieces/data.yaml --epochs 100
```

The best weights land in `runs/detect/<name>/weights/best.pt`. The sidecar picks
them up automatically after a training run and reloads the model.

## HTTP API (used by the Go server)

| Method | Path              | Body / query                          | Result |
|--------|-------------------|---------------------------------------|--------|
| GET    | `/health`         | –                                     | `{ready, model, weights, classes, trained}` |
| POST   | `/detect`         | `{image: base64, confidence: 0.25}`   | `{model, detections:[{class,confidence,box}]}` |
| POST   | `/train`          | `{dataset, base_model, epochs, imgsz, batch, name}` | training job |
| GET    | `/train/status`   | `?id=<job>`                           | training job |
| GET    | `/dataset`        | –                                     | `{path, classes, train_count, val_count, per_class}` |
| POST   | `/dataset/sample` | `{image, boxes:[{class,box}], split, name}` | `{name, split, boxes}` |
