# ChessRobot HTTP Server — примеры использования

## Запуск

```bash
# Тестовый режим (без подключения к роботу)
./build/chessrobot-server --dry-run --http :8080

# С подключённым роботом
./build/chessrobot-server --port /dev/ttyUSB0 --baud 115200 --http :8080

# Только API, без Stockfish
./build/chessrobot-server --no-engine --http :8080
```

> Плата — **MKS Robin E3/E3D** с прошивкой **Marlin 2.1.x** (см.
> `firmware/marlin/README.md`). Порт, handshake и кинематика берутся из
> `config.json`; протокол описан в `docs/protocol.md`.

Базовый адрес в примерах ниже — `http://localhost:8080`.

## Состояние и доска

### Статус сервера

```bash
curl -s localhost:8080/api/health | jq
```

```json
{ "status": "ok", "uptime_s": 42, "engine": true, "engine_name": "Stockfish 16",
  "dry_run": false, "side_to_move": "white" }
```

### Позиция на доске

```bash
curl -s localhost:8080/api/board | jq
```

```json
{
  "fen": "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1",
  "side_to_move": "white",
  "human_side": "white",
  "robot_side": "black",
  "human_to_move": true,
  "robot_to_move": false,
  "status": "playing",
  "in_check": false,
  "game_over": false,
  "legal_moves": ["a2a3", "b2b3", "..."],
  "ascii": "  a b c d e f g h\n8 r n b q k b n r ...",
  "move_history": [],
  "captured_count": 0
}
```

`human_side`/`robot_side` фиксируются до партии, `human_to_move`/`robot_to_move`
показывают, чья сейчас очередь.

### Легальные ходы с клетки

```bash
curl -s "localhost:8080/api/moves?square=e2" | jq
```

```json
{ "square": "e2", "moves": ["e2e3", "e2e4"] }
```

### Новая партия и выбор цвета

Цвет человека выбирается до партии; сторона робота — противоположная и дальше
не меняется.

```bash
# Человек играет чёрными, робот (Stockfish) — белыми и ходит первым
curl -s -XPOST localhost:8080/api/game/new \
  -H 'Content-Type: application/json' -d '{"human_color":"black"}' | jq
# {"fen":"...","side_to_move":"white","human_side":"black","robot_side":"white",
#  "human_to_move":false,"robot_to_move":true,"...":"..."}

# Без поля human_color сохраняется текущий выбор (по умолчанию белые)
curl -s -XPOST localhost:8080/api/game/new | jq
```

### Сброс / загрузка позиции

```bash
# Начать заново с теми же цветами
curl -s -XPOST localhost:8080/api/board/reset | jq

curl -s -XPOST localhost:8080/api/board/load \
  -H 'Content-Type: application/json' \
  -d '{"fen":"rnbqkbnr/pppp1ppp/8/4p3/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 0 2"}' | jq
```

## Ходы человека

### Зафиксировать ход, сделанный руками

Человек переставляет фигуры сам: эндпоинт проверяет ход и записывает его, рука
не двигается (`executed` остаётся `false`). Ход за сторону робота отклоняется.

```bash
curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"e2e4"}' | jq
```

```json
{
  "move": "e2e4",
  "san": "e4",
  "executed": false,
  "state": { "fen": "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1", "..." : "..." }
}
```

Поле `captured`, `castle`, `en_passant`, `promotion` появляются, когда ход их
подразумевает.

Недопустимый ход и ход не своей стороны:

```bash
curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"e2e5"}'
# {"error":"illegal move: e2e5"}   (HTTP 422)

curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"e7e5"}'
# {"error":"not the human's turn: white to move"}   (HTTP 403)
```

### Ход человека по камере

```bash
# Камера видит расстановку после хода человека — ход фиксируется в истории
curl -s -XPOST localhost:8080/api/vision/scan | jq
# {"applied":{"applied":true,"move":"e2e4","san":"e4","loaded":false,"state":{...}},"result":{...}}
```

Если расстановку не объясняет ровно один легальный ход человека, распознанная
позиция загружается целиком (`"loaded": true`). Права на рокировку и поле взятия
на проходе камера не видит, поэтому ход распознаётся только по расстановке.

## Движок (Stockfish)

Анализ доступен для любой позиции, кроме текущей позиции партии, когда ход за
человеком: её движок не разбирает, иначе человек получил бы подсказку
(`403 {"error":"engine analysis of the human's turn is disabled: ..."}`).
Позиция партии всегда задаётся без `fen` (или тем же `fen`) — так проще всего не
попасть на этот запрет.

### Анализ позиции

```bash
curl -s -XPOST localhost:8080/api/engine/analyze \
  -H 'Content-Type: application/json' \
  -d '{"fen":"startpos","movetime_ms":500,"multipv":3}' | jq
```

### Лучший ход

```bash
curl -s -XPOST localhost:8080/api/engine/bestmove \
  -H 'Content-Type: application/json' \
  -d '{"fen":"startpos","depth":12}'
# {"best_move":"e2e4","score":"+0.32","final":{...}}
```

### Движок играет за сторону робота

Позиция всегда берётся из партии; при `execute:true` (по умолчанию) ход сразу
выполняется на руке. Пока очередь человека, эндпоинт отвечает
`409 {"error":"the engine plays only the robot's side: it is the human's turn"}`.

```bash
curl -s -XPOST localhost:8080/api/engine/play \
  -H 'Content-Type: application/json' \
  -d '{"movetime_ms":1000}' | jq
```

## Робот

```bash
curl -s localhost:8080/api/robot/status | jq

curl -s -XPOST localhost:8080/api/robot/home | jq
curl -s -XPOST localhost:8080/api/robot/calibrate | jq

curl -s -XPOST localhost:8080/api/robot/grip \
  -H 'Content-Type: application/json' -d '{"action":"close"}'

curl -s -XPOST localhost:8080/api/robot/move \
  -H 'Content-Type: application/json' -d '{"from":"a1","to":"a2"}'

curl -s -XPOST localhost:8080/api/robot/raw \
  -H 'Content-Type: application/json' -d '{"command":"M114"}'
```

## Из браузера / JS

```js
const res = await fetch("/api/engine/bestmove", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ fen: "startpos", movetime_ms: 500 }),
});
const { best_move } = await res.json();
```

## Локальная панель (HMI)

Локальный экран 16×4 и его меню доступны по сети. `GET /api/hmi` возвращает
текущие строки экрана и состояние меню, `POST /api/hmi/event` имитирует
нажатие кнопки (короткое нажатие по умолчанию, `"kind":"long"` — долгое,
то есть аварийный стоп).

```bash
# Что сейчас на экране
curl -s localhost:8080/api/hmi | jq

# Открыть меню (кнопка OK)
curl -s -XPOST localhost:8080/api/hmi/event \
  -H 'Content-Type: application/json' -d '{"button":"ok"}'

# Перейти к следующему пункту
curl -s -XPOST localhost:8080/api/hmi/event -d '{"button":"next"}'

# Аварийный стоп (долгое нажатие)
curl -s -XPOST localhost:8080/api/hmi/event -d '{"button":"ok","kind":"long"}'
```

Если панель отключена в конфиге (`hmi.enabled: false`), оба эндпоинта
отвечают `503`.

Меню: **New game** (текущий цвет), **Play as White**, **Play as Black** —
цвет выбирается до партии; **Engine move** — ход движка за робота; **Scan
board** — распознать доску; homing, калибровка, захват, подсветка, **About**.
В покое экран показывает, чья очередь и кто этой стороной играет
(`White: you`, `Black: robot`).

## Типовой сценарий партии

1. `POST /api/game/new {"human_color":"white"}` — выбор цвета человека
2. `POST /api/robot/home`
3. Ходит человек (сам переставляет фигуры): `POST /api/move {"move":"e2e4"}`
   или скан камерой: `POST /api/vision/scan`
4. Отвечает движок за робота: `POST /api/engine/play {"movetime_ms":1000}`
5. Повторять шаги 3–4 до конца; состояние всегда в `GET /api/board`.
   Пока очередь человека, `POST /api/engine/analyze` и `/api/engine/bestmove`
   отвечают `403` — подсказок нет.

Если человек играет чёрными, после шага 2 сразу идёт шаг 4: первый ход робота.

## Обработка ошибок

| Код | Когда | Пример тела |
|-----|-------|-------------|
| `400` | Битый JSON, FEN или клетка | `{"error":"invalid square: z9"}` |
| `403` | Ход/анализ не своей стороны | `{"error":"not the human's turn: white to move"}` |
| `404` | Неизвестный путь | `{"error":"not found"}` |
| `409` | Ход движка, когда очередь человека | `{"error":"the engine plays only the robot's side: it is the human's turn"}` |
| `422` | Недопустимый ход | `{"error":"illegal move: e2e5"}` |
| `502` | Ошибка робота/движка | `{"error":"travel above target: unreachable"}` |
| `503` | Stockfish недоступен | `{"error":"stockfish engine is not available"}` |

