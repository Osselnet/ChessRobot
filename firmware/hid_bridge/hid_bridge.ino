/*
  hid_bridge.ino — USB-HID мост локальной панели шахматного робота.

  Плата: Arduino Pro Micro (ATmega32U4), ядро "Arduino AVR Boards".

  Устройство представляется кастомным USB-HID и полностью совпадает с
  ожиданиями Go-сервера (internal/hmi/display_hid.go, internal/hmi/hid.go)
  и секцией "hmi" в config.json.

  ==== ВХОДНОЙ отчёт (устройство -> Raspberry Pi): 8 байт, БЕЗ номера ====
    байт 0   битовая маска УДЕРЖИВАЕМЫХ кнопок: бит0=OK, бит1=NEXT, бит2=PREV
    байт 1   защёлкнутые события КОРОТКОГО нажатия (отправляется один раз)
    байт 2   защёлкнутые события ДОЛГОГО  нажатия (отправляется один раз)
    байты 3..7 = 0 (резерв)
    Go-клиент читает биты 0..2 байта 0 (buttons.ok_bit/next_bit/prev_bit).

  ==== ВЫХОДНОЙ отчёт №1 (Raspberry Pi -> устройство): 17 байт данных ====
    байт 0       номер строки ЖКИ (0..3)
    байты 1..16  текст строки (ASCII, ровно 16 символов)

  ==== ВЫХОДНОЙ отчёт №2: 1 байт данных ====
    байт 0       подсветка: 0 = выкл, 1 = вкл

  На хосте обмен идёт через /dev/hidrawN:
    read()  — входные отчёты (первый байт = байт 0, т.к. отчёт без номера);
    write() — SET_REPORT по control-эндпоинту (HID-интерфейс объявлен только
              с IN-эндпоинтом), data-стадия начинается с номера отчёта,
              поэтому прошивка видит в байте 0 команду: 1 = строка, 2 = подсветка.

  Выбор дисплея: LCD_ROWS = 4 (16x4) или 2 (16x2).
*/

#include <LiquidCrystal.h>
#include <HID.h>   // HID_SET_REPORT, HIDDescriptor, D_HIDREPORT, USBSetup, USB_*

// ============================== Настройки ==============================
#define LCD_ROWS        4     // 4 -> 16x4, 2 -> 16x2
#define LCD_COLS        16

#define LCD_RS          4
#define LCD_EN          5
#define LCD_D4          6
#define LCD_D5          7
#define LCD_D6          8
#define LCD_D7          9
#define LCD_BL          10    // -1, если подсветка не управляется с платы

#define BTN_OK          2
#define BTN_NEXT        3
#define BTN_PREV        18    // A0

#define BTN_ACTIVE_LOW  1     // кнопки замыкают пин на GND (INPUT_PULLUP)
#define DEBOUNCE_MS     25    // подавление дребезга
#define LONG_PRESS_MS   800   // порог длинного нажатия (совпадает с hmi.long_press_ms)
#define HEARTBEAT_MS    1000  // периодическая переотправка состояния

// ==================== HID report descriptor ====================
static const uint8_t _hidReportDescriptor[] PROGMEM = {
  // --- Collection (Application), Vendor Defined Page 0xFF00 ---
  0x06, 0x00, 0xFF,   // Usage Page (Vendor Defined 0xFF00)
  0x09, 0x01,         // Usage (0x01)
  0xA1, 0x01,         // Collection (Application)

  // входной отчёт: байт 0 — 8 бит кнопок
  0x15, 0x00,         //   Logical Minimum (0)
  0x25, 0x01,         //   Logical Maximum (1)
  0x75, 0x01,         //   Report Size (1)
  0x95, 0x08,         //   Report Count (8)
  0x19, 0x01,         //   Usage Minimum (1)
  0x29, 0x08,         //   Usage Maximum (8)
  0x81, 0x02,         //   Input (Data,Var,Abs)   -> байт 0
  // байты 1..7 — резерв (константы)
  0x75, 0x08,         //   Report Size (8)
  0x95, 0x07,         //   Report Count (7)
  0x81, 0x03,         //   Input (Const,Var,Abs)  -> байты 1..7

  // выходной отчёт №1: строка ЖКИ (row + 16 символов = 17 байт)
  0x06, 0x00, 0xFF,   //   Usage Page (Vendor Defined 0xFF00)
  0x85, 0x01,         //   Report ID (1)
  0x09, 0x02,         //   Usage (0x02)
  0x75, 0x08,         //   Report Size (8)
  0x95, 0x11,         //   Report Count (17)
  0x91, 0x02,         //   Output (Data,Var,Abs)

  // выходной отчёт №2: подсветка (1 байт)
  0x85, 0x02,         //   Report ID (2)
  0x09, 0x03,         //   Usage (0x03)
  0x75, 0x08,         //   Report Size (8)
  0x95, 0x01,         //   Report Count (1)
  0x91, 0x02,         //   Output (Data,Var,Abs)

  0xC0                // End Collection
};

// ============ Приём отчётов от хоста (control SET_REPORT) ============
// SET_REPORT приходит в контексте USB-прерывания, поэтому обработчик setup()
// лишь складывает данные в очередь, а сама работа с ЖКИ делается в loop().
#define RXQ_LEN          8
#define MAX_REPORT_BYTES 18   // 1 (номер отчёта) + 17 байт данных

struct RxSlot {
  uint8_t len;
  uint8_t data[MAX_REPORT_BYTES];
};

static volatile RxSlot   g_rx[RXQ_LEN];
static volatile uint8_t  g_rxHead = 0;   // пишет USB-ISR
static volatile uint8_t  g_rxTail = 0;   // читает loop()

// ======================= USB-HID устройство =======================
class HIDBridge : public PluggableUSBModule {
public:
  HIDBridge() : PluggableUSBModule(1, 1, _epType) {
    _epType[0] = EP_TYPE_INTERRUPT_IN;
    PluggableUSB().plug(this);
  }

  // Описать HID-интерфейс: 1 интерфейс, 1 IN-эндпоинт (interrupt).
  int getInterface(uint8_t* interfaceCount) {
    *interfaceCount += 1;
    HIDDescriptor hidInterface = {
      D_INTERFACE(pluggedInterface, 1, USB_DEVICE_CLASS_HUMAN_INTERFACE,
                  HID_SUBCLASS_NONE, HID_PROTOCOL_NONE),
      D_HIDREPORT(sizeof(_hidReportDescriptor)),
      D_ENDPOINT(USB_ENDPOINT_IN(pluggedEndpoint), USB_ENDPOINT_TYPE_INTERRUPT,
                 USB_EP_SIZE, 0x01)
    };
    return USB_SendControl(0, &hidInterface, sizeof(hidInterface));
  }

  // Отдать хосту report descriptor по запросу GET_DESCRIPTOR.
  int getDescriptor(USBSetup& setup) {
    if (setup.bmRequestType != REQUEST_DEVICETOHOST_STANDARD_INTERFACE) return 0;
    if (setup.wValueH != HID_REPORT_DESCRIPTOR_TYPE) return 0;
    if (setup.wIndex != pluggedInterface) return 0;
    return USB_SendControl(TRANSFER_PGM, _hidReportDescriptor,
                           sizeof(_hidReportDescriptor));
  }

  // Обработка HID-запросов класса (в т.ч. SET_REPORT от write() в /dev/hidrawN).
  bool setup(USBSetup& setup) {
    if (pluggedInterface != setup.wIndex) return false;

    uint8_t request     = setup.bRequest;
    uint8_t requestType = setup.bmRequestType;

    if (requestType == REQUEST_DEVICETOHOST_CLASS_INTERFACE) {
      if (request == HID_GET_REPORT) {
        uint8_t zeros[8] = {0};
        USB_SendControl(0, zeros, sizeof(zeros));
        return true;
      }
      if (request == HID_GET_IDLE)     { return true; }
      if (request == HID_GET_PROTOCOL) { return true; }
    }

    if (requestType == REQUEST_HOSTTODEVICE_CLASS_INTERFACE) {
      if (request == HID_SET_IDLE)     { return true; }
      if (request == HID_SET_PROTOCOL) { return true; }
      if (request == HID_SET_REPORT) {
        uint16_t len = setup.wLength;
        if (len > MAX_REPORT_BYTES) len = MAX_REPORT_BYTES;
        if (len >= 1) {
          uint8_t head = g_rxHead;
          uint8_t next = (uint8_t)((head + 1) & (RXQ_LEN - 1));
          if (next != g_rxTail) {          // есть место в очереди
            uint8_t tmp[MAX_REPORT_BYTES];
            USB_RecvControl(tmp, len);     // читаем data-стадию control-трансфера
            g_rx[head].len = (uint8_t)len;
            for (uint8_t i = 0; i < len; i++) g_rx[head].data[i] = tmp[i];
            g_rxHead = next;
          }
        }
        return true;
      }
    }
    return false;
  }

  // Отправить входной отчёт (без номера — отчёт не нумерованный).
  int sendReport(const void* data, int len) {
    return USB_Send(pluggedEndpoint, data, len);
  }

private:
  uint8_t _epType[1];
};

static HIDBridge bridge;
static LiquidCrystal lcd(LCD_RS, LCD_EN, LCD_D4, LCD_D5, LCD_D6, LCD_D7);

// ============================== Кнопки ==============================
struct Btn {
  uint8_t  pin;
  uint8_t  bit;
  uint8_t  stable;        // 1 = нажата (после подавления дребезга)
  uint8_t  lastRaw;       // последнее «сырое» состояние
  uint8_t  longFired;     // порог длинного нажатия уже отработал
  uint32_t rawChangedAt;  // когда в последний раз изменилось «сырое» состояние
  uint32_t pressedAt;     // когда кнопка стабильно нажалась
};

static Btn g_btn[3] = {
  { BTN_OK,   0, 0, 0, 0, 0, 0 },
  { BTN_NEXT, 1, 0, 0, 0, 0, 0 },
  { BTN_PREV, 2, 0, 0, 0, 0, 0 },
};

static uint8_t  g_held    = 0;    // маска удерживаемых кнопок
static uint8_t  g_shortEv = 0;    // защёлкнутые короткие нажатия
static uint8_t  g_longEv  = 0;    // защёлкнутые длинные нажатия

static uint8_t  g_sent0 = 0, g_sent1 = 0, g_sent2 = 0;
static uint8_t  g_sentValid = 0;
static uint32_t g_lastHeartbeat = 0;

// Логическое состояние кнопки (1 = нажата).
static inline uint8_t readPin(uint8_t pin) {
  uint8_t v = digitalRead(pin);
#if BTN_ACTIVE_LOW
  return (v == LOW) ? 1 : 0;
#else
  return (v == HIGH) ? 1 : 0;
#endif
}

// Считать кнопки: подавить дребезг, распознать короткое/длинное нажатие.
static void pollButtons(uint32_t now) {
  for (uint8_t i = 0; i < 3; i++) {
    uint8_t raw = readPin(g_btn[i].pin);

    if (raw != g_btn[i].lastRaw) {
      g_btn[i].lastRaw = raw;
      g_btn[i].rawChangedAt = now;
    }
    if ((uint32_t)(now - g_btn[i].rawChangedAt) < DEBOUNCE_MS) continue;

    if (raw == g_btn[i].stable) {
      // Состояние стабильно. Пока кнопка удерживается — проверяем порог.
      if (raw && !g_btn[i].longFired &&
          (uint32_t)(now - g_btn[i].pressedAt) >= LONG_PRESS_MS) {
        g_btn[i].longFired = 1;
        g_longEv |= (uint8_t)(1 << g_btn[i].bit);
      }
      continue;
    }

    // Переход состояния (после подавления дребезга).
    g_btn[i].stable = raw;
    uint8_t mask = (uint8_t)(1 << g_btn[i].bit);
    if (raw) {
      g_btn[i].pressedAt = now;
      g_btn[i].longFired = 0;
      g_held |= mask;
    } else {
      g_held &= (uint8_t)~mask;
      if (!g_btn[i].longFired) g_shortEv |= mask;  // порог не был достигнут
      g_btn[i].longFired = 0;
    }
  }
}

// Отправить входной отчёт, если состояние изменилось (или по heartbeat).
static void sendInputState(uint32_t now, uint8_t force) {
  uint8_t rep[8] = {0};
  rep[0] = g_held;
  rep[1] = g_shortEv;
  rep[2] = g_longEv;

  uint8_t changed = force || !g_sentValid ||
                    rep[0] != g_sent0 || rep[1] != g_sent1 || rep[2] != g_sent2 ||
                    (uint32_t)(now - g_lastHeartbeat) >= HEARTBEAT_MS;
  if (!changed) return;

  bridge.sendReport(rep, sizeof(rep));

  g_sent0 = rep[0];
  g_sent1 = 0;   // события доставлены — защёлки сбрасываются
  g_sent2 = 0;
  g_sentValid = 1;
  g_lastHeartbeat = now;
  g_shortEv = 0;
  g_longEv = 0;
}

// ============================== ЖКИ ==============================
static void setBacklight(uint8_t on) {
#if LCD_BL >= 0
  digitalWrite(LCD_BL, on ? HIGH : LOW);
#else
  (void)on;
#endif
}

// Применить полученный от хоста отчёт (вне ISR, поэтому ЖКИ трогать можно).
static void applyReport(const uint8_t* data, uint8_t len) {
  if (len < 1) return;
  uint8_t id = data[0];

  if (id == 1) {                       // строка ЖКИ
    if (len < (uint8_t)(2 + LCD_COLS)) return;
    uint8_t row = data[1];
    if (row >= LCD_ROWS) return;
    lcd.setCursor(0, row);
    for (uint8_t c = 0; c < LCD_COLS; c++) lcd.write(data[2 + c]);
  } else if (id == 2) {                // подсветка
    if (len < 2) return;
    setBacklight(data[1] != 0);
  }
}

// ============================== setup / loop ==============================
void setup() {
  pinMode(BTN_OK,   INPUT_PULLUP);
  pinMode(BTN_NEXT, INPUT_PULLUP);
  pinMode(BTN_PREV, INPUT_PULLUP);

#if LCD_BL >= 0
  pinMode(LCD_BL, OUTPUT);
  digitalWrite(LCD_BL, HIGH);
#endif

  lcd.begin(LCD_COLS, LCD_ROWS);
  lcd.clear();
  lcd.setCursor(0, 0);
  lcd.print(F("ChessRobot HID"));
  if (LCD_ROWS > 1) {
    lcd.setCursor(0, 1);
    lcd.print(F("waiting host..."));
  }

  uint32_t now = millis();
  g_held = 0;
  for (uint8_t i = 0; i < 3; i++) {
    g_btn[i].lastRaw      = readPin(g_btn[i].pin);
    g_btn[i].stable       = g_btn[i].lastRaw;
    g_btn[i].rawChangedAt = now;
    g_btn[i].pressedAt    = now;
    g_btn[i].longFired    = 0;
    if (g_btn[i].stable) g_held |= (uint8_t)(1 << g_btn[i].bit);
  }
  g_lastHeartbeat = now;
}

void loop() {
  uint32_t now = millis();

  pollButtons(now);

  // Применить накопившиеся отчёты от хоста.
  while (g_rxTail != g_rxHead) {
    uint8_t len = g_rx[g_rxTail].len;
    uint8_t buf[MAX_REPORT_BYTES];
    for (uint8_t i = 0; i < len; i++) buf[i] = g_rx[g_rxTail].data[i];
    g_rxTail = (uint8_t)((g_rxTail + 1) & (RXQ_LEN - 1));
    applyReport(buf, len);
  }

  sendInputState(now, 0);
}


