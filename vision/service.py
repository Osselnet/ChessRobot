#!/usr/bin/env python3
"""ChessRobot vision sidecar: YOLOv8-nano inference and training over HTTP.

The Go server starts this process automatically (see internal/vision/sidecar.go)
and talks to it through internal/vision/client.go.

Endpoints
    GET  /health            service and model status
    POST /detect            {"image": <base64>, "confidence": 0.25} -> detections
    POST /train             start a training run, returns a job
    GET  /train/status?id=  training progress
    GET  /dataset           dataset statistics
    POST /dataset/sample    store one labelled image in the dataset

The service starts even when ultralytics is not installed: /health then reports
ready=false and /detect answers 503, so the rest of the robot keeps working.
"""

from __future__ import annotations

import argparse
import base64
import json
import os
import threading
import time
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

# The twelve piece classes. The Go side accepts both these long names and the
# short form ("wP", "bN", ...); keep the order stable, it defines the class ids.
CLASSES = [
    "white_pawn", "white_rook", "white_knight", "white_bishop", "white_queen", "white_king",
    "black_pawn", "black_rook", "black_knight", "black_bishop", "black_queen", "black_king",
]
SHORT = {
    "white_pawn": "wP", "white_rook": "wR", "white_knight": "wN", "white_bishop": "wB",
    "white_queen": "wQ", "white_king": "wK",
    "black_pawn": "bP", "black_rook": "bR", "black_knight": "bN", "black_bishop": "bB",
    "black_queen": "bQ", "black_king": "bK",
}
LABEL_TO_INDEX: dict[str, int] = {}
for _i, _c in enumerate(CLASSES):
    LABEL_TO_INDEX[_c] = _i
    LABEL_TO_INDEX[SHORT[_c]] = _i

STATE = {
    "model": None,
    "error": None,
    "weights": None,
    "base_model": "yolov8n.pt",
    "imgsz": 640,
    "epochs": 100,
    "dataset": "datasets/pieces",
    "jobs": {},  # id -> job dict
}
LOCK = threading.Lock()


def log(*parts: object) -> None:
    print("[vision]", *parts, flush=True)


# ---------------------------------------------------------------------------
# Model
# ---------------------------------------------------------------------------

def load_model():
    """Load the YOLO model, preferring trained weights over the base model."""
    if STATE["model"] is not None:
        return STATE["model"]
    try:
        from ultralytics import YOLO
    except Exception as exc:  # pragma: no cover - depends on the environment
        STATE["error"] = "ultralytics not installed: %s" % exc
        return None

    weights = STATE["weights"] if STATE["weights"] and os.path.exists(STATE["weights"]) else STATE["base_model"]
    try:
        STATE["model"] = YOLO(weights)
        STATE["weights"] = weights
        STATE["error"] = None
        log("loaded model", weights)
    except Exception as exc:  # pragma: no cover
        STATE["error"] = "cannot load weights %s: %s" % (weights, exc)
        return None
    return STATE["model"]


def run_detect(image_bytes: bytes, confidence: float):
    model = load_model()
    if model is None:
        raise RuntimeError(STATE["error"] or "model not available")

    import io

    from PIL import Image

    image = Image.open(io.BytesIO(image_bytes)).convert("RGB")
    results = model.predict(image, conf=confidence, imgsz=STATE["imgsz"], verbose=False)

    detections = []
    for result in results:
        names = result.names
        for box in result.boxes:
            cls = int(box.cls[0])
            label = names.get(cls, str(cls)) if isinstance(names, dict) else names[cls]
            xyxy = [float(v) for v in box.xyxy[0]]
            detections.append({
                "class": label,
                "confidence": float(box.conf[0]),
                "box": {"x1": xyxy[0], "y1": xyxy[1], "x2": xyxy[2], "y2": xyxy[3]},
            })
    return detections


# ---------------------------------------------------------------------------
# Dataset
# ---------------------------------------------------------------------------

def _split_dir(split: str) -> str:
    return "val" if str(split).lower().startswith("val") else "train"


def add_sample(payload: dict) -> dict:
    image_b64 = payload.get("image") or ""
    if not image_b64:
        raise ValueError("'image' is required")
    try:
        raw = base64.b64decode(image_b64)
    except Exception as exc:
        raise ValueError("invalid base64 image: %s" % exc)

    import io

    from PIL import Image

    image = Image.open(io.BytesIO(raw)).convert("RGB")
    width, height = image.size
    split = _split_dir(payload.get("split", "train"))
    name = payload.get("name") or ("sample_%s" % uuid.uuid4().hex[:12])

    img_dir = os.path.join(STATE["dataset"], "images", split)
    lbl_dir = os.path.join(STATE["dataset"], "labels", split)
    os.makedirs(img_dir, exist_ok=True)
    os.makedirs(lbl_dir, exist_ok=True)
    image.save(os.path.join(img_dir, name + ".jpg"), quality=92)

    lines = []
    for box in payload.get("boxes", []):
        index = LABEL_TO_INDEX.get(str(box.get("class", "")).lower())
        if index is None:
            continue
        b = box.get("box", {})
        x1, y1, x2, y2 = float(b.get("x1", 0)), float(b.get("y1", 0)), float(b.get("x2", 0)), float(b.get("y2", 0))
        lines.append("%d %.6f %.6f %.6f %.6f" % (
            index,
            ((x1 + x2) / 2) / width,
            ((y1 + y2) / 2) / height,
            abs(x2 - x1) / width,
            abs(y2 - y1) / height,
        ))
    with open(os.path.join(lbl_dir, name + ".txt"), "w", encoding="utf-8") as fh:
        fh.write("\n".join(lines))

    write_data_yaml()
    return {"name": name, "split": split, "boxes": len(lines)}


def write_data_yaml() -> None:
    os.makedirs(STATE["dataset"], exist_ok=True)
    path = os.path.join(STATE["dataset"], "data.yaml")
    lines = [
        "path: %s" % os.path.abspath(STATE["dataset"]),
        "train: images/train",
        "val: images/val",
        "names:",
    ]
    lines += ["  %d: %s" % (i, c) for i, c in enumerate(CLASSES)]
    with open(path, "w", encoding="utf-8") as fh:
        fh.write("\n".join(lines) + "\n")


def dataset_stats() -> dict:
    root = STATE["dataset"]
    stats = {"path": root, "classes": CLASSES, "train_count": 0, "val_count": 0, "per_class": {}}
    for split in ("train", "val"):
        img_dir = os.path.join(root, "images", split)
        count = 0
        if os.path.isdir(img_dir):
            count = len([f for f in os.listdir(img_dir) if f.lower().endswith((".jpg", ".jpeg", ".png"))])
        stats["%s_count" % split] = count

        lbl_dir = os.path.join(root, "labels", split)
        if os.path.isdir(lbl_dir):
            for fname in os.listdir(lbl_dir):
                if not fname.endswith(".txt"):
                    continue
                try:
                    with open(os.path.join(lbl_dir, fname), encoding="utf-8") as fh:
                        for line in fh:
                            parts = line.split()
                            if not parts:
                                continue
                            idx = int(float(parts[0]))
                            label = CLASSES[idx] if 0 <= idx < len(CLASSES) else str(idx)
                            stats["per_class"][label] = stats["per_class"].get(label, 0) + 1
                except Exception:
                    continue
    return stats


# ---------------------------------------------------------------------------
# Training
# ---------------------------------------------------------------------------

def start_training(payload: dict) -> dict:
    job_id = uuid.uuid4().hex[:8]
    epochs = int(payload.get("epochs") or STATE.get("epochs") or 100)
    dataset = payload.get("dataset") or STATE["dataset"]
    job = {
        "id": job_id,
        "status": "queued",
        "progress": 0.0,
        "message": "queued",
        "weights": "",
        "epochs": epochs,
        "started_at": time.strftime("%Y-%m-%dT%H:%M:%S"),
    }
    with LOCK:
        STATE["jobs"][job_id] = job
    threading.Thread(target=_train_worker, args=(job_id, payload, dataset, epochs), daemon=True).start()
    return job


def _train_worker(job_id: str, payload: dict, dataset: str, epochs: int) -> None:
    job = STATE["jobs"][job_id]
    data_yaml = os.path.join(dataset, "data.yaml")
    if not os.path.exists(data_yaml):
        write_data_yaml()
    base = payload.get("base_model") or STATE["base_model"]
    name = payload.get("name") or ("pieces-%s" % job_id)

    job.update(status="running", message="training %d epochs on %s" % (epochs, data_yaml))
    try:
        from ultralytics import YOLO

        model = YOLO(base)

        def on_epoch(trainer) -> None:
            job["progress"] = round((float(getattr(trainer, "epoch", 0)) + 1) / max(epochs, 1), 4)

        model.add_callback("on_train_epoch_end", on_epoch)
        results = model.train(
            data=data_yaml,
            epochs=epochs,
            imgsz=int(payload.get("imgsz") or STATE["imgsz"]),
            batch=int(payload.get("batch") or 8),
            name=name,
            verbose=False,
        )
        save_dir = str(getattr(results, "save_dir", "runs/detect/" + name))
        best = os.path.join(save_dir, "weights", "best.pt")
        if os.path.exists(best):
            STATE["weights"] = best
            STATE["model"] = None  # force a reload with the new weights
        job.update(status="done", progress=1.0, message="finished", weights=best)
        log("training done:", best)
    except Exception as exc:  # pragma: no cover
        job.update(status="failed", message=str(exc))
        log("training failed:", exc)


# ---------------------------------------------------------------------------
# HTTP API
# ---------------------------------------------------------------------------

class Handler(BaseHTTPRequestHandler):
    server_version = "ChessRobotVision/1.0"

    def log_message(self, fmt, *args):  # route access logs through log()
        log(fmt % args)

    def _send(self, status: int, payload) -> None:
        body = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _read_json(self) -> dict:
        length = int(self.headers.get("Content-Length") or 0)
        if length <= 0:
            return {}
        raw = self.rfile.read(length)
        return json.loads(raw.decode("utf-8")) if raw else {}

    def do_GET(self) -> None:
        path = self.path.split("?", 1)[0]
        if path == "/health":
            ready = load_model() is not None
            self._send(200, {
                "ready": ready,
                "model": "yolov8n",
                "weights": STATE["weights"] or "",
                "classes": CLASSES,
                "device": "cpu",
                "trained": bool(STATE["weights"] and STATE["weights"] != STATE["base_model"]),
            })
            return
        if path == "/train/status":
            job_id = parse_qs(urlparse(self.path).query).get("id", [""])[0]
            job = STATE["jobs"].get(job_id)
            if job is None:
                self._send(404, {"error": "unknown job"})
                return
            self._send(200, job)
            return
        if path == "/dataset":
            self._send(200, dataset_stats())
            return
        self._send(404, {"error": "not found"})

    def do_POST(self) -> None:
        path = self.path.split("?", 1)[0]
        try:
            payload = self._read_json()
        except Exception as exc:
            self._send(400, {"error": "invalid JSON: %s" % exc})
            return

        try:
            if path == "/detect":
                image = base64.b64decode(payload.get("image") or "")
                conf = float(payload.get("confidence") or 0.25)
                self._send(200, {"model": "yolov8n", "detections": run_detect(image, conf)})
                return
            if path == "/train":
                self._send(200, start_training(payload))
                return
            if path == "/dataset/sample":
                self._send(200, add_sample(payload))
                return
        except RuntimeError as exc:
            self._send(503, {"error": str(exc)})
            return
        except ValueError as exc:
            self._send(400, {"error": str(exc)})
            return
        except Exception as exc:  # pragma: no cover
            self._send(500, {"error": str(exc)})
            return
        self._send(404, {"error": "not found"})


def main() -> None:
    parser = argparse.ArgumentParser(description="ChessRobot YOLOv8-nano vision sidecar")
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=8756)
    parser.add_argument("--weights", default="", help="trained weights (default: base model)")
    parser.add_argument("--model", default="yolov8n.pt", help="base checkpoint")
    parser.add_argument("--imgsz", type=int, default=640)
    parser.add_argument("--epochs", type=int, default=100, help="default training epochs")
    parser.add_argument("--dataset", default="datasets/pieces")
    args = parser.parse_args()

    STATE["weights"] = args.weights or None
    STATE["base_model"] = args.model
    STATE["imgsz"] = args.imgsz
    STATE["epochs"] = args.epochs
    STATE["dataset"] = args.dataset

    write_data_yaml()
    server = ThreadingHTTPServer((args.host, args.port), Handler)
    log("listening on http://%s:%d (dataset: %s)" % (args.host, args.port, args.dataset))
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()


if __name__ == "__main__":
    main()



