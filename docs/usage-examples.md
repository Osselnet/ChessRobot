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
  "status": "playing",
  "in_check": false,
  "game_over": false,
  "legal_moves": ["a2a3", "b2b3", "..."],
  "ascii": "  a b c d e f g h\n8 r n b q k b n r ...",
  "move_history": [],
  "captured_count": 0
}
```

### Легальные ходы с клетки

```bash
curl -s "localhost:8080/api/moves?square=e2" | jq
```

```json
{ "square": "e2", "moves": ["e2e3", "e2e4"] }
```

### Сброс / загрузка позиции

```bash
curl -s -XPOST localhost:8080/api/board/reset | jq

curl -s -XPOST localhost:8080/api/board/load \
  -H 'Content-Type: application/json' \
  -d '{"fen":"rnbqkbnr/pppp1ppp/8/4p3/4P3/8/PPPP1PPP/RNBQKBNR w KQkq - 0 2"}' | jq
```

## Ходы

### Сделать ход (и выполнить его на руке)

```bash
curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"e2e4"}' | jq
```

```json
{
  "move": "e2e4",
  "san": "e4",
  "executed": true,
  "state": { "fen": "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR b KQkq e3 0 1", "..." : "..." }
}
```

Поле `captured`, `castle`, `en_passant`, `promotion` появляются, когда ход их
подразумевает (взятая фигура автоматически уезжает в лоток).

### Ход без движения руки

```bash
curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"g1f3","execute":false}' | jq
```

Недопустимый ход:

```bash
curl -s -XPOST localhost:8080/api/move \
  -H 'Content-Type: application/json' \
  -d '{"move":"e2e5"}'
# {"error":"illegal move: e2e5"}   (HTTP 422)
```

## Движок (Stockfish)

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

### Движок играет за сторону, чья очередь

Без `fen` используется текущая позиция партии; при `execute:true` (по умолчанию)
ход сразу выполняется на руке.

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

## Типовой сценарий партии

1. `POST /api/board/reset`
2. `POST /api/robot/home`
3. Ходит человек: `POST /api/move {"move":"e2e4"}`
4. Отвечает движок: `POST /api/engine/play {"movetime_ms":1000}`
5. Повторять шаги 3–4 до конца; состояние всегда в `GET /api/board`.

## Обработка ошибок

| Код | Когда | Пример тела |
|-----|-------|-------------|
| `400` | Битый JSON, FEN или клетка | `{"error":"invalid square: z9"}` |
| `404` | Неизвестный путь | `{"error":"not found"}` |
| `422` | Недопустимый ход | `{"error":"illegal move: e2e5"}` |
| `502` | Ошибка робота/движка | `{"error":"travel above target: unreachable"}` |
| `503` | Stockfish недоступен | `{"error":"stockfish engine is not available"}` |

