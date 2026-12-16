# ChessRobot HTTP Server

HTTP/JSON (REST) сервер, который управляет роботизированной рукой, переставляющей
шахматные фигуры, хранит авторитетное состояние партии и предоставляет анализ
позиции через шахматный движок **Stockfish**.

Сервер слушает HTTP и отдаёт простые JSON-эндпоинты — любой клиент (веб-UI,
скрипт, сервис на Raspberry Pi) может играть партию и двигать руку без
специального протокола.

## Возможности

- **Шахматные правила**: полная генерация легальных ходов (рокировка, взятие на
  проходе, превращение), FEN, SAN, определение мата/пата/ничьих.
- **Stockfish (UCI)**: анализ позиции, лучший ход, режим «движок играет».
- **Робот-рука**: pick-and-place, сброс взятых фигур в лоток, homing,
  калибровка, прямой доступ к G-code.
- **Единая партия**: ход сначала выполняется физически, затем фиксируется на
  доске, чтобы железо и логика не расходились.
- **Локальная панель (HMI)**: ЖК 16×4 и 3 кнопки по USB HID — игра, homing,
  захват и аварийный стоп без веб-клиента (см. ниже).
- **Камера и распознавание фигур**: USB-видеокамера + нейросеть **YOLOv8-nano**,
  обученная на фото ваших фигур. Сканирование физической доски → FEN,
  калибровка по 4 углам, сбор датасета и обучение модели (см. ниже).

## Оборудование

- **Контроллер**: Makerbase **MKS Robin E3 / E3D** (STM32F103RCT6)
- **Прошивка**: **Marlin 2.1.x** (см. `firmware/marlin/`)
- **Приводы**: 3 шаговых двигателя (**TMC2208**, слоты X/Y/Z) + сервопривод захвата
- **Рука**: uStepper Robot Arm (3 вращательных сустава: база / плечо / локоть)
- **Связь**: последовательный порт (USB-serial CH340), **G-code**

> Кинематика руки считается на стороне сервера (Go). В Marlin отправляются
> **углы суставов** как оси X/Y/Z, где 1 единица = 1 градус.

## Архитектура

```
┌──────────────┐   HTTP / JSON    ┌───────────────────────────┐   G-code    ┌──────────────────┐
│  Web UI /    │ ◄──────────────► │  HTTP Server (Go)         │ ◄─────────► │  MKS Robin E3D   │
│  Client /    │    REST API      │  chess rules + game       │  (serial)   │  Marlin 2.1.x    │
│  Script      │                  │  robot arm + Stockfish    │             └──────────────────┘
└──────────────┘                  │  USB camera + YOLOv8-nano │
                                  └───┬───────────┬───────────┘
                    stdin/stdout (UCI)│           │HTTP/JSON
                                      ▼           ▼
                            ┌──────────────┐  ┌────────────────────┐
                            │  Stockfish   │  │ vision sidecar (py)│
                            └──────────────┘  │  YOLOv8-nano       │
                                              └─────────┬──────────┘
                                                        │ ffmpeg (frames)
                                              ┌─────────▼──────────┐
                                              │  USB camera        │
                                              └────────────────────┘
```

## Быстрый старт

```bash
# Сборка
make build            # -> build/chessrobot-server

# Запуск без железа (только логическая доска, движок — если найден Stockfish)
make dry-run          # http://localhost:8080

# Запуск с реальной рукой
./build/chessrobot-server --port /dev/ttyUSB0 --baud 115200 --http :8080

# Windows
./build/chessrobot-server.exe --port COM3 --baud 115200 --http :8080
```

Откройте `http://localhost:8080/` — там страница со списком эндпоинтов.

## Флаги командной строки

| Флаг | Описание |
|------|----------|
| `--port <name>` | Последовательный порт (переопределяет `config.json`) |
| `--baud <rate>` | Скорость порта |
| `--config <file>` | Путь к конфигу (по умолчанию `config.json`) |
| `--http <addr>` | Адрес HTTP, например `:8080` (переопределяет `config.json`) |
| `--engine <path>` | Путь к исполняемому файлу Stockfish |
| `--dry-run` | Без последовательного порта |
| `--no-engine` | Не запускать Stockfish |
| `--camera <dev>` | Камера (`/dev/video0`, имя DirectShow, URL) или `mock` |
| `--no-camera` | Не открывать USB-камеру |
| `--no-vision` | Не запускать распознавание фигур |
| `--vision-url <url>` | URL уже запущенного vision-сайдкара |
| `--vision-port <n>` | Порт для автозапускаемого сайдкара |

## HTTP API

| Метод | Путь | Описание |
|-------|------|----------|
| GET  | `/api/health` | Состояние сервера, движка и робота |
| GET  | `/api/board` | Текущая позиция, легальные ходы, статус |
| GET  | `/api/moves?square=e2` | Легальные ходы (можно от одной клетки) |
| POST | `/api/board/reset` | Сброс в начальную позицию |
| POST | `/api/board/load` | Загрузка позиции из FEN |
| POST | `/api/move` | Сделать ход и выполнить его на руке |
| GET  | `/api/robot/status` | Статус и углы суставов |
| POST | `/api/robot/home` | Homing руки (`G28`) |
| POST | `/api/robot/calibrate` | Homing + отчёт эндостопов |
| POST | `/api/robot/grip` | Открыть/закрыть захват |
| POST | `/api/robot/move` | Прямое физическое перемещение между клетками |
| POST | `/api/robot/raw` | Произвольная G-code команда |
| GET  | `/api/engine` | Имя и автор движка |
| POST | `/api/engine/analyze` | Анализ позиции (строки `info`) |
| POST | `/api/engine/bestmove` | Лучший ход для позиции |
| POST | `/api/engine/play` | Движок играет текущую позицию |
| GET  | `/api/camera` | Состояние USB-камеры |
| POST | `/api/camera/snapshot` | Снимок кадра (`image/jpeg`) |
| GET  | `/api/vision` | Детектор, модель и калибровка |
| POST | `/api/vision/detect` | Распознать фигуры на кадре |
| POST | `/api/vision/scan` | Распознать доску → FEN (и загрузить в партию) |
| POST | `/api/vision/calibrate` | Получить/задать калибровку по 4 углам |
| POST | `/api/vision/train` | Запустить обучение YOLOv8-nano |
| GET  | `/api/vision/train/status` | Прогресс обучения |
| GET  | `/api/vision/dataset` | Статистика датасета |
| POST | `/api/vision/dataset/sample` | Добавить размеченный кадр в датасет |
| GET  | `/api/hmi` | Экран локальной панели и состояние меню |
| POST | `/api/hmi/event` | Сымитировать нажатие локальной кнопки |

### Примеры (curl)

```bash
# Состояние доски
curl -s localhost:8080/api/board

# Сделать ход (и выполнить его на руке)
curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"e2e4"}'

# Ход без физического исполнения
curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"e2e4","execute":false}'

# Анализ позиции (по умолчанию — текущая на доске)
curl -s -XPOST localhost:8080/api/engine/analyze \
  -H 'Content-Type: application/json' \
  -d '{"fen":"startpos","movetime_ms":500}'

# Лучший ход
curl -s -XPOST localhost:8080/api/engine/bestmove \
  -H 'Content-Type: application/json' \
  -d '{"fen":"startpos","depth":12}'

# Движок играет за сторону, чья очередь (и двигает руку)
curl -s -XPOST localhost:8080/api/engine/play \
  -H 'Content-Type: application/json' \
  -d '{"movetime_ms":1000}'

# Сброс и homing
curl -s -XPOST localhost:8080/api/board/reset
curl -s -XPOST localhost:8080/api/robot/home

# Статус
curl -s localhost:8080/api/health
curl -s localhost:8080/api/robot/status
```

### Коды ответов

| Код | Значение |
|-----|----------|
| `200` | Успех |
| `400` | Некорректный запрос (битый JSON/FEN/клетка) |
| `404` | Неизвестный путь |
| `422` | Запрос корректен, но ход недопустим |
| `502` | Ошибка на стороне движка/робота (последовательный порт, G-code) |
| `503` | Недоступны движок Stockfish, камера или vision-сайдкар |

Ошибка всегда возвращается как `{"error":"..."}`.

## Конфигурация

Все параметры — в `config.json` (см. также `internal/config/config.go`):

| Секция | Назначение |
|--------|-----------|
| `server` | Адрес и порт HTTP-сервера |
| `serial` | Порт, baud, таймаут |
| `marlin` | Handshake (`M115`), checksums, оси homing, feedrate |
| `robot` | Координаты доски, высоты Z, домашняя позиция, лоток взятых фигур |
| `arm_dimensions` | Геометрия руки: длины звеньев, смещение плеча и инструмента (мм) |
| `joints` | Пределы углов суставов (град) и режим локтя |
| `servo` | Углы открытия/закрытия захвата |
| `engine` | Путь к Stockfish, потоки, хэш, skill/elo, лимиты поиска |
| `camera` | USB-камера: устройство/URL, формат ввода, разрешение, ffmpeg |
| `vision` | YOLOv8-nano: сайдкар, модель/веса, порог, калибровка доски, датасет |
| `hmi` | Локальная панель: HID-устройства, размер экрана, тайминги кнопок |

Секция `robot.tray` задаёт, куда складываются взятые фигуры:

```json
"tray": { "x_mm": 170, "y_mm": 130, "step_x_mm": 24, "step_y_mm": 24, "columns": 6, "z_mm": 5 }
```

### Геометрия руки и раскладка доски

`arm_dimensions` описывает руку uStepper Robot Arm Rev 4 по измеренным
константам из `Documents/ustepperArmKinematics.pdf` (Table 1.1):

| Поле | Значение | Смысл |
|------|----------|-------|
| `base_height_mm` | 73 | Высота оси плеча (шестерён) над столом (L2) |
| `shoulder_offset_mm` | 47 | Вынос оси плеча от оси поворота базы (Lo) |
| `upper_arm_mm` | 182 | Звено «плечо → локоть» (Al) |
| `forearm_mm` | 188 | Звено «локоть → запястье» (Au) |
| `tool_offset_mm` / `tool_drop_mm` | 0 / 0 | Куда вынесен кончик инструмента относительно запястья |

Отсюда рабочая зона: примерно от 53 до 417 мм по радиусу от оси базы, причём
плечо не должно опускаться ниже 10° от горизонта — это жёсткое ограничение
механики (иначе перекашиваются параллелограммные тяги руки). Поэтому доска —
240 мм (клетка 30 мм), центр на оси X базы, а база в 130 мм позади её ближнего
края: клетки лежат в 146…370 мм от оси базы. Турнирная доска с клеткой 45 мм
(360 мм) в зону не входит — её дальние углы в 548 мм от оси. Текущую зону
отдаёт `GET /api/robot/status` в поле `reach_mm`.

`tool_offset_mm` и `tool_drop_mm` — свойство захвата, а не руки: у штатного
гриппера uStepper это 40 и 70 мм. Для шахматного захвата их надо измерить и
прописать, иначе модель будет считать кончик инструмента не там, где он есть.

### Локальная панель (HMI)

Опциональная панель: ЖК-дисплей **16×4** и **3 кнопки**, подключённые как USB
HID. Панель использует те же объекты партии, руки и движка, что и HTTP API,
поэтому локальные и веб-команды действуют на одно состояние, а экран
отражает ходы, сделанные по сети.

```json
"hmi": {
  "enabled": true,
  "device": "/dev/hidraw0",
  "display_device": "/dev/hidraw1",
  "report_size": 8,
  "width": 16, "height": 4,
  "long_press_ms": 800,
  "refresh_ms": 500,
  "backlight": true,
  "buttons": { "ok_bit": 0, "next_bit": 1, "prev_bit": 2 }
}
```

- `device` — hidraw-устройство кнопок (битовое поле в HID-отчёте);
- `display_device` — hidraw-устройство дисплея;
- кнопки: **OK** — открыть меню / выбрать пункт, **NEXT/PREV** — навигация;
- долгое нажатие (> `long_press_ms`) — **аварийный стоп**;
- пункты меню: новая партия, ход движка, homing, калибровка, открыть/закрыть
  захват, подсветка, о сервере;
- если `device`/`display_device` пусты или недоступны, панель переходит в
  безопасный режим (кадры в лог / кнопки отключены), а сервер стартует как обычно.

Локальные кнопки можно сымитировать по сети:

```bash
curl -s localhost:8080/api/hmi
curl -s -XPOST localhost:8080/api/hmi/event -d '{"button":"ok"}'
curl -s -XPOST localhost:8080/api/hmi/event -d '{"button":"ok","kind":"long"}'
```

## Шахматный движок (Stockfish)

Сервер запускает Stockfish дочерним процессом и общается с ним по протоколу
**UCI** (stdin/stdout). Поиск сериализуется — в один момент выполняется только
один анализ.

- Если `engine.path` пуст, сервер ищет `stockfish` в `PATH` (`FindBinary`).
- Если бинарник не найден, сервер всё равно стартует: эндпоинты движка
  отвечают `503`, а доска и рука продолжают работать.
- `engine.enabled: false` или флаг `--no-engine` полностью отключают движок.

## Камера и распознавание фигур (YOLOv8-nano)

USB-камера, закреплённая над доской, и нейросеть **YOLOv8-nano** позволяют
прочитать физическую позицию и синхронизировать её с логической партией.

- **Захват кадра** — через `ffmpeg` (один короткий процесс на снимок), без
  CGO и внешних Go-зависимостей. Поддерживаются V4L2 (Linux), DirectShow
  (Windows), AVFoundation (macOS) и MJPEG/snapshot по HTTP.
- **Инференс и обучение** — в Python-сайдкаре `vision/service.py` (обёртка над
  `ultralytics`). Сервер сам запускает его при старте (`vision.auto_start`).
- **Распознавание доски** — по 4 углам доски вычисляются центры 64 клеток
  (билинейная интерполяция), детекции привязываются к клеткам и собирается FEN.
- **Деградация** — если камера, `ffmpeg` или `ultralytics` недоступны, сервер
  всё равно стартует: соответствующие эндпоинты отвечают `503`, доска и рука
  продолжают работать. Без устройства камера отдаёт синтетические кадры (mock).

### Классы фигур

12 классов: `white_pawn`, `white_rook`, `white_knight`, `white_bishop`,
`white_queen`, `white_king` и чёрные аналоги. Допускается и короткая форма
`wP`/`bN`/… (имена классов при обучении — на ваше усмотрение).

### Калибровка

Порядок углов — по часовой стрелке, начиная от угла у клетки **a8**:

```bash
curl -s -XPOST localhost:8080/api/vision/calibrate \
  -H 'Content-Type: application/json' \
  -d '{"corners":[[120,80],[1000,90],[990,960],[110,950]]}'
```

### Сканирование доски

```bash
# Только распознать (без изменения партии)
curl -s -XPOST localhost:8080/api/vision/scan \
  -H 'Content-Type: application/json' -d '{"apply":false}'

# Распознать и загрузить позицию в партию (по умолчанию apply=true)
curl -s -XPOST localhost:8080/api/vision/scan
```

Пункт меню **«Scan board»** на локальной панели делает то же самое.

### Обучение на своих фото

```bash
# 1. Установить зависимости сайдкара
make vision-setup            # python -m pip install -r vision/requirements.txt

# 2. Добавлять размеченные кадры (например, из веб-UI)
curl -s -XPOST localhost:8080/api/vision/dataset/sample \
  -H 'Content-Type: application/json' \
  -d '{"image":"<base64>","boxes":[{"class":"white_pawn","box":{"x1":120,"y1":340,"x2":180,"y2":400}}]}'

# 3. Посмотреть статистику датасета
curl -s localhost:8080/api/vision/dataset

# 4. Запустить обучение и следить за прогрессом
curl -s -XPOST localhost:8080/api/vision/train -d '{"epochs":100}'
curl -s 'localhost:8080/api/vision/train/status?id=<job id>'
```

После обучения сайдкар сам подхватывает `best.pt`. Альтернативно — напрямую:
`python vision/train.py --data datasets/pieces/data.yaml --epochs 100`.
Подробности — в [`vision/README.md`](vision/README.md) и
[`docs/vision.md`](docs/vision.md).

## Протокол связи с платой (G-code)

Сервер общается с платой по G-code (Marlin). Полное описание — в
[`docs/protocol.md`](docs/protocol.md). Кратко:

```
-> M115\n                 # версия прошивки (handshake)
-> G28 X Y Z\n            # homing
-> G0 X<t1> Y<t2> Z<t3> F<feed>\n   # углы суставов, градусы
-> M400\n                 # дождаться завершения движения
-> M114\n                 # текущие углы
-> M280 P0 S<angle>\n     # сервопривод захвата
<- ok\n                   # подтверждение
<- Error: ...\n           # ошибка
```

## Прошивка

Плата управления работает на Marlin 2.1.x. Инструкция по сборке и прошивке — в
[`firmware/marlin/README.md`](firmware/marlin/README.md), список изменений
конфигурации — в `firmware/marlin/Configuration_overlay.h`.

USB-HID адаптер локальной панели (дисплей + 3 кнопки) реализован на
**Arduino Pro Micro** — скетч [`firmware/hid_bridge/hid_bridge.ino`](firmware/hid_bridge/hid_bridge.ino),
описание и протокол — в [`firmware/hid_bridge/README.md`](firmware/hid_bridge/README.md).

## Шахматная доска

Доска 8x8, координаты:
- Буквы: a-h (колонки)
- Цифры: 1-8 (ряды)

Каждая клетка имеет физические координаты (X, Y) в мм, заданные в конфигурации.
Ход задаётся в UCI-нотации (`e2e4`, `e7e8q`), внутренне проверяется движком
правил и затем выполняется рукой.

## Структура проекта

```
cmd/server/          точка входа: HTTP-сервер, serial, Stockfish, камера, vision
internal/api/        REST/JSON эндпоинты и middleware
internal/chess/      правила, легальные ходы, FEN, SAN, статус
internal/game/       авторитетная партия (правила + рука)
internal/hmi/        локальная панель: 16×4 ЖК, кнопки HID, меню
internal/engine/     UCI-клиент Stockfish
internal/camera/     захват кадров с USB-камеры (ffmpeg, mock-режим)
internal/vision/     YOLOv8-nano: клиент сайдкара, калибровка, распознавание FEN
internal/robot/      кинематика и pick-and-place примитивы
internal/marlin/     G-code клиент
internal/serial/     последовательный порт
internal/config/     загрузка config.json
vision/              Python-сайдкар: service.py (инференс+обучение), train.py
```

## Разработка и тесты

```bash
make fmt      # gofmt
make vet      # go vet ./...
make test     # go test ./...
```

Тесты автономны: правила проверяются perft-тестами (до позиции Kiwipete), а
движок — через фейковый UCI-процесс (тот же тестовый бинарник), поэтому
установка Stockfish не требуется.


