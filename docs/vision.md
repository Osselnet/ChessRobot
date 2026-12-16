# Камера и распознавание фигур (YOLOv8-nano)

## Обзор

Для «нативной» игры сервер умеет читать физическую доску через USB-камеру и
распознавать фигуры нейросетью **YOLOv8-nano**, обученной на ваших фото.
Распознанная позиция превращается в **FEN** и применяется к логической партии:
если расстановка — ровно та, к которой ведёт один легальный ход человека, ход
фиксируется в истории (`game.SyncFEN`), иначе позиция загружается целиком.

Компоненты:

| Слой | Где | Отвечает за |
|------|-----|-------------|
| Захват кадра | `internal/camera` | кадр с камеры (ffmpeg) или mock-кадр |
| Инференс/обучение | `vision/service.py` | YOLOv8-nano (ultralytics) |
| Клиент сайдкара | `internal/vision` | HTTP-клиент, калибровка, сборка FEN |
| Оркестрация | `internal/api`, `internal/hmi` | REST-эндпоинты и пункт меню |

```
USB camera ──ffmpeg──► internal/camera ──JPEG──► internal/vision ──HTTP/JSON──► vision/service.py
                                                        │                         (YOLOv8-nano)
                                                   калибровка 4 углов
                                                        ▼
                                            FEN → game.SyncFEN (ход / загрузка)
```

## Захват кадра

`internal/camera` не тянет CGO-зависимости: кадр берётся короткоживущим
процессом `ffmpeg` (по одному на снимок). Формат ввода выбирается по
`camera.input_format` (`auto` — по ОС):

| ОС | Формат | Пример `camera.device` |
|----|--------|------------------------|
| Linux | `v4l2` | `/dev/video0` |
| Windows | `dshow` | `USB Camera` (имя устройства) |
| macOS | `avfoundation` | `0` (индекс) |
| Любая | `url` | `http://host:8081/video` (MJPEG/snapshot) |

Если `camera.device` пуст или `camera.mock: true`, камера отдаёт
синтетический кадр (шахматную «шахматку»), так что весь конвейер, API и тесты
работают без железа.

Если `ffmpeg` не найден — сервер стартует, `/api/camera` сообщает
`available: false`, а снимок отвечает `502`.

## Калибровка доски

Калибровка — это 4 внешних угла игрового поля в пикселях кадра. Порядок по
часовой стрелке, начиная от угла у клетки **a8** (при белых снизу это
верхний-левый угол):

| Индекс | Клетка рядом |
|--------|--------------|
| `corners[0]` | a8 (верх-лево) |
| `corners[1]` | h8 (верх-право) |
| `corners[2]` | h1 (низ-право) |
| `corners[3]` | a1 (низ-лево) |

Центр каждой клетки вычисляется билинейной интерполяцией четырёх углов, что
точно для неподвижной камеры сверху.

```bash
curl -s -XPOST localhost:8080/api/vision/calibrate \
  -H 'Content-Type: application/json' \
  -d '{"corners":[[120,80],[1000,90],[990,960],[110,950]]}'

# Текущее состояние
curl -s localhost:8080/api/vision
```

Калибровку можно задать и в `config.json` (`vision.calibration.corners`).

## Распознавание и FEN

`POST /api/vision/scan`:

- берёт кадр с камеры (или `image` из base64 в теле),
- запускает детектор,
- привязывает боксы к клеткам (по центру бокса, ближайшая клетка),
- собирает FEN; при двух детекциях на клетку побеждает более уверенная,
- при `apply: true` (по умолчанию) применяет скан к партии: ход человека
  фиксируется в истории, иначе позиция загружается целиком.

```bash
curl -s -XPOST localhost:8080/api/vision/scan \
  -H 'Content-Type: application/json' -d '{"apply":false}'
```

Ответ содержит `result.fen`, `result.board` (клетка → класс), `result.ignored`
(детекции вне доски/неизвестного класса) и, при `apply`, `applied` — как скан
согласован с партией (`move`/`san` при распознанном ходе человека, `loaded` при
полной загрузке) — и `state` партии.

Сторона хода задаётся `side_to_move` (`"w"`/`"b"`); по умолчанию берётся
сторона робота — считается, что скан фиксирует ход человека, после которого
ходит робот.

## Обучение на своих фото

1. Установите зависимости: `make vision-setup` (или
   `python -m pip install -r vision/requirements.txt`).
2. Собирайте размеченные кадры:

   ```bash
   curl -s -XPOST localhost:8080/api/vision/dataset/sample \
     -H 'Content-Type: application/json' \
     -d '{"image":"<base64>","split":"train","boxes":[
           {"class":"white_pawn","box":{"x1":120,"y1":340,"x2":180,"y2":400}}]}'
   ```

   Сайдкар сохраняет картинку и YOLO-label, обновляет `data.yaml`.

3. Проверьте объём: `curl -s localhost:8080/api/vision/dataset`
   (число изображений и экземпляров по классам).

4. Запустите обучение:

   ```bash
   curl -s -XPOST localhost:8080/api/vision/train \
     -H 'Content-Type: application/json' \
     -d '{"epochs":100,"imgsz":640,"batch":8}'
   curl -s 'localhost:8080/api/vision/train/status?id=<job>'
   ```

   Или напрямую: `python vision/train.py --data datasets/pieces/data.yaml`.

Лучшие веса (`runs/detect/<name>/weights/best.pt`) сайдкар подхватывает
автоматически после обучения.

## Структура датасета (YOLO)

```
datasets/pieces/
  data.yaml
  images/train/*.jpg   images/val/*.jpg
  labels/train/*.txt   labels/val/*.txt
```

Классы (порядок фиксирован): `white_pawn`, `white_rook`, `white_knight`,
`white_bishop`, `white_queen`, `white_king`, `black_pawn`, `black_rook`,
`black_knight`, `black_bishop`, `black_queen`, `black_king`. В Go также
принимается короткая форма `wP`…`bK`.

## Конфигурация

```json
"camera": {
  "enabled": true,
  "device": "/dev/video0",
  "input_format": "auto",
  "width": 1280, "height": 720, "fps": 15,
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
  "calibration": { "corners": [[0,0],[0,0],[0,0],[0,0]] }
}
```

Поля `model`, `weights`, `imgsz`, `epochs` и `dataset_dir` передаются
автозапускаемому сайдкару флагами (`--model`, `--weights`, `--imgsz`, `--epochs`,
`--dataset`) и задают значения по умолчанию для инференса и обучения. Поля
`epochs`, `imgsz`, `batch`, `base_model`, `dataset` в теле `POST /api/vision/train`
переопределяют их на один запуск.

## Флаги и коды ответов

| Флаг | Действие |
|------|----------|
| `--camera <dev>` | камера или `mock` |
| `--no-camera` | не открывать камеру |
| `--no-vision` | не запускать распознавание |
| `--vision-url <url>` | подключиться к уже запущенному сайдкару |
| `--vision-port <n>` | порт автозапускаемого сайдкара |

| Код | Значение |
|-----|----------|
| `400` | битый запрос (JSON/углы/пустое изображение) |
| `502` | ошибка захвата кадра или сайдкара |
| `503` | камера/сайдкар/детектор недоступны |
