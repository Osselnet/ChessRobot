#!/usr/bin/env python3
"""Train YOLOv8-nano on the chess-piece dataset.

Usage:
    python vision/train.py --data datasets/pieces/data.yaml --epochs 100

The dataset directory uses the YOLO layout (images/{train,val},
labels/{train,val}, data.yaml). New samples can be collected at runtime through
POST /api/vision/dataset/sample on the running server.
"""

from __future__ import annotations

import argparse


def main() -> None:
    parser = argparse.ArgumentParser(description="Train the chess-piece detector")
    parser.add_argument("--data", default="datasets/pieces/data.yaml", help="dataset description")
    parser.add_argument("--base", default="yolov8n.pt", help="base checkpoint")
    parser.add_argument("--epochs", type=int, default=100)
    parser.add_argument("--imgsz", type=int, default=640)
    parser.add_argument("--batch", type=int, default=8)
    parser.add_argument("--name", default="pieces", help="run name (runs/detect/<name>)")
    args = parser.parse_args()

    from ultralytics import YOLO

    model = YOLO(args.base)
    results = model.train(data=args.data, epochs=args.epochs, imgsz=args.imgsz, batch=args.batch, name=args.name)
    save_dir = getattr(results, "save_dir", "runs/detect/" + args.name)
    print("training complete: %s" % save_dir)
    print("best weights: %s/weights/best.pt" % save_dir)


if __name__ == "__main__":
    main()
