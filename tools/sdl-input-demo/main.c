/*
 * SDL2 input test app for Handbeam.
 *
 * Prints game controller and touch events to stdout and shows them on screen,
 * so the agent's virtual gamepad and touchscreen can be exercised end to end.
 */

#define _GNU_SOURCE

#include <SDL.h>
#include <SDL_atomic.h>
#include <SDL_ttf.h>

#include <ctype.h>
#include <math.h>
#include <signal.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

#define WIN_W 640
#define WIN_H 480
#define MAX_LOG_LINES 15
#define LOG_TEXT_LEN 160
#define MAX_FINGERS 10
#define MAX_CONTROLLERS 8
#define TONE_MIN_MS 180

typedef enum {
  CAT_SYS,
  CAT_CTRL,
  CAT_TOUCH,
} Category;

typedef struct {
  Category cat;
  char text[LOG_TEXT_LEN];
  SDL_Texture *tex;
  int w;
  int h;
} LogLine;

typedef struct {
  bool active;
  SDL_FingerID id;
  float x;
  float y;
  float pressure;
} Finger;

typedef struct {
  const char *label;
  SDL_GameControllerAxis axis;
  bool centered;
  SDL_Texture *label_tex;
  int label_w;
  int label_h;
} AxisMeter;

static volatile sig_atomic_t g_running = 1;

static SDL_Window *g_window = NULL;
static SDL_Renderer *g_renderer = NULL;
static TTF_Font *g_font = NULL;
static TTF_Font *g_font_small = NULL;
static TTF_Font *g_font_bold = NULL;

static SDL_Texture *g_title_tex = NULL;
static SDL_Texture *g_hint_tex = NULL;
static SDL_Texture *g_status_tex = NULL;
static int g_title_w, g_title_h;
static int g_hint_w, g_hint_h;
static int g_status_w, g_status_h;

static LogLine g_log[MAX_LOG_LINES];
static int g_log_count = 0;
static int g_log_head = 0;
static int g_line_h = 16;

typedef struct {
  SDL_GameController *pad;
  SDL_JoystickID instance;
  char name[48];
} ControllerSlot;

static ControllerSlot g_controllers[MAX_CONTROLLERS];
static int g_controller_count = 0;
static SDL_GameController *g_controller = NULL;
static Finger g_fingers[MAX_FINGERS];
static bool g_dirty = true;
static int g_renderer_is_accelerated = 0;

static SDL_AudioDeviceID g_audio_device = 0;
static SDL_AudioSpec g_audio_spec;
static SDL_atomic_t g_tone_held;
static SDL_atomic_t g_tone_freq;
static SDL_atomic_t g_tone_min_until;
static bool g_button_held[SDL_CONTROLLER_BUTTON_MAX];
static bool g_trigger_held[2];

static AxisMeter g_axes[] = {
    {"LX", SDL_CONTROLLER_AXIS_LEFTX, true, NULL, 0, 0},
    {"LY", SDL_CONTROLLER_AXIS_LEFTY, true, NULL, 0, 0},
    {"RX", SDL_CONTROLLER_AXIS_RIGHTX, true, NULL, 0, 0},
    {"RY", SDL_CONTROLLER_AXIS_RIGHTY, true, NULL, 0, 0},
    {"LT", SDL_CONTROLLER_AXIS_TRIGGERLEFT, false, NULL, 0, 0},
    {"RT", SDL_CONTROLLER_AXIS_TRIGGERRIGHT, false, NULL, 0, 0},
};

static void on_signal(int sig) {
  (void)sig;
  g_running = 0;
}

static SDL_Color cat_color(Category cat) {
  switch (cat) {
    case CAT_CTRL:
      return (SDL_Color){134, 239, 172, 255};
    case CAT_TOUCH:
      return (SDL_Color){103, 232, 249, 255};
    default:
      return (SDL_Color){148, 163, 184, 255};
  }
}

static const char *cat_tag(Category cat) {
  switch (cat) {
    case CAT_CTRL:
      return "[CTRL]";
    case CAT_TOUCH:
      return "[TOUCH]";
    default:
      return "[SYS]";
  }
}

static SDL_Texture *make_text_texture(TTF_Font *font, const char *text, SDL_Color color, int *w,
                                     int *h) {
  if (!g_renderer || !font || !text) return NULL;
  SDL_Surface *surf = TTF_RenderUTF8_Blended(font, text, color);
  if (!surf) return NULL;
  SDL_Texture *tex = SDL_CreateTextureFromSurface(g_renderer, surf);
  if (tex) {
    if (w) *w = surf->w;
    if (h) *h = surf->h;
  }
  SDL_FreeSurface(surf);
  return tex;
}

static void draw_texture(SDL_Texture *tex, int x, int y) {
  if (!tex) return;
  SDL_Rect dst = {x, y, 0, 0};
  SDL_QueryTexture(tex, NULL, NULL, &dst.w, &dst.h);
  SDL_RenderCopy(g_renderer, tex, NULL, &dst);
}

static void update_status_texture(void) {
  char status[160];
  if (g_controller_count == 0) {
    snprintf(status, sizeof(status), "Controller: none connected");
  } else if (g_controller_count == 1) {
    snprintf(status, sizeof(status), "Controller: %s", g_controllers[0].name);
  } else {
    int used = snprintf(status, sizeof(status), "Controllers: %s", g_controllers[0].name);
    for (int i = 1; i < g_controller_count && used > 0 && used < (int)sizeof(status); i++) {
      used += snprintf(status + used, sizeof(status) - (size_t)used, ", %s", g_controllers[i].name);
    }
  }
  if (g_status_tex) SDL_DestroyTexture(g_status_tex);
  g_status_tex = make_text_texture(g_font_small, status, (SDL_Color){203, 213, 225, 255},
                                   &g_status_w, &g_status_h);
}

static void add_log(Category cat, const char *fmt, ...) {
  char body[LOG_TEXT_LEN - 16];
  va_list ap;
  va_start(ap, fmt);
  vsnprintf(body, sizeof(body), fmt, ap);
  va_end(ap);

  LogLine *slot;
  if (g_log_count < MAX_LOG_LINES) {
    slot = &g_log[g_log_count++];
  } else {
    slot = &g_log[g_log_head];
    if (slot->tex) {
      SDL_DestroyTexture(slot->tex);
      slot->tex = NULL;
    }
    g_log_head = (g_log_head + 1) % MAX_LOG_LINES;
  }
  slot->cat = cat;
  snprintf(slot->text, sizeof(slot->text), "%s %s", cat_tag(cat), body);
  slot->tex = make_text_texture(g_font, slot->text, cat_color(cat), &slot->w, &slot->h);

  struct timespec ts;
  clock_gettime(CLOCK_REALTIME, &ts);
  struct tm tm_now;
  localtime_r(&ts.tv_sec, &tm_now);
  char tbuf[32];
  strftime(tbuf, sizeof(tbuf), "%H:%M:%S", &tm_now);
  printf("%s.%03ld %s\n", tbuf, ts.tv_nsec / 1000000L, slot->text);
  fflush(stdout);
  g_dirty = true;
}

static void upper_copy(char *dst, size_t dst_len, const char *src) {
  if (!src) {
    snprintf(dst, dst_len, "?");
    return;
  }
  size_t i = 0;
  for (; src[i] && i + 1 < dst_len; i++) {
    dst[i] = (char)toupper((unsigned char)src[i]);
  }
  dst[i] = '\0';
}

static int button_tone_freq(int button) {
  switch (button) {
    case SDL_CONTROLLER_BUTTON_A:
      return 440;
    case SDL_CONTROLLER_BUTTON_B:
      return 494;
    case SDL_CONTROLLER_BUTTON_X:
      return 523;
    case SDL_CONTROLLER_BUTTON_Y:
      return 587;
    case SDL_CONTROLLER_BUTTON_LEFTSHOULDER:
      return 659;
    case SDL_CONTROLLER_BUTTON_RIGHTSHOULDER:
      return 784;
    case SDL_CONTROLLER_BUTTON_BACK:
      return 349;
    case SDL_CONTROLLER_BUTTON_START:
      return 466;
    case SDL_CONTROLLER_BUTTON_GUIDE:
      return 262;
    case SDL_CONTROLLER_BUTTON_DPAD_UP:
      return 330;
    case SDL_CONTROLLER_BUTTON_DPAD_DOWN:
      return 294;
    case SDL_CONTROLLER_BUTTON_DPAD_LEFT:
      return 311;
    case SDL_CONTROLLER_BUTTON_DPAD_RIGHT:
      return 370;
    default:
      return 440;
  }
}

static void refresh_tone_held(void) {
  int held = 0;
  for (int i = 0; i < SDL_CONTROLLER_BUTTON_MAX; i++) {
    if (g_button_held[i]) held++;
  }
  for (int i = 0; i < 2; i++) {
    if (g_trigger_held[i]) held++;
  }
  for (int i = 0; i < MAX_FINGERS; i++) {
    if (g_fingers[i].active) held++;
  }
  SDL_AtomicSet(&g_tone_held, held);
}

static void start_tone(int freq) {
  SDL_AtomicSet(&g_tone_freq, freq);
  SDL_AtomicSet(&g_tone_min_until, (int)(SDL_GetTicks() + TONE_MIN_MS));
}

static void audio_callback(void *userdata, Uint8 *stream, int len) {
  (void)userdata;
  int channels = g_audio_spec.channels > 0 ? g_audio_spec.channels : 2;
  int frames = len / (channels * (int)sizeof(Sint16));
  Sint16 *out = (Sint16 *)stream;

  int freq = SDL_AtomicGet(&g_tone_freq);
  if (freq <= 0) freq = 440;
  int held = SDL_AtomicGet(&g_tone_held);
  Uint32 until = (Uint32)SDL_AtomicGet(&g_tone_min_until);
  bool min_hold = (Sint32)(until - SDL_GetTicks()) > 0;
  double target = (held > 0 || min_hold) ? 0.25 : 0.0;

  static double phase = 0.0;
  static double gain = 0.0;
  const double two_pi = 2.0 * 3.14159265358979323846;
  double step = two_pi * (double)freq / (double)g_audio_spec.freq;
  for (int i = 0; i < frames; i++) {
    gain += (target - gain) * 0.0025;
    double sample = sin(phase) * gain;
    phase += step;
    if (phase >= two_pi) phase -= two_pi;
    Sint16 value = (Sint16)(sample * 32767.0);
    for (int c = 0; c < channels; c++) out[i * channels + c] = value;
  }
}

static void init_audio(void) {
  if (SDL_InitSubSystem(SDL_INIT_AUDIO) != 0) {
    add_log(CAT_SYS, "audio unavailable: %s", SDL_GetError());
    return;
  }
  SDL_AudioSpec want;
  SDL_zero(want);
  want.freq = 48000;
  want.format = AUDIO_S16SYS;
  want.channels = 2;
  want.samples = 512;
  want.callback = audio_callback;
  g_audio_device = SDL_OpenAudioDevice(NULL, 0, &want, &g_audio_spec, 0);
  if (g_audio_device == 0) {
    add_log(CAT_SYS, "audio unavailable: %s", SDL_GetError());
    SDL_QuitSubSystem(SDL_INIT_AUDIO);
    return;
  }
  SDL_PauseAudioDevice(g_audio_device, 0);
  const char *driver = SDL_GetCurrentAudioDriver();
  add_log(CAT_SYS, "audio out: %s %d Hz %d ch (SDL)", driver ? driver : "?", g_audio_spec.freq,
          g_audio_spec.channels);
}

static Finger *find_finger(SDL_FingerID id, bool create) {
  for (int i = 0; i < MAX_FINGERS; i++) {
    if (g_fingers[i].active && g_fingers[i].id == id) return &g_fingers[i];
  }
  if (!create) return NULL;
  for (int i = 0; i < MAX_FINGERS; i++) {
    if (!g_fingers[i].active) {
      memset(&g_fingers[i], 0, sizeof(g_fingers[i]));
      g_fingers[i].active = true;
      g_fingers[i].id = id;
      return &g_fingers[i];
    }
  }
  return NULL;
}

static void handle_touch(const SDL_TouchFingerEvent *tf, const char *action) {
  SDL_FingerID id = tf->fingerId;
  Finger *finger = find_finger(id, strcmp(action, "up") != 0);
  if (finger) {
    finger->x = tf->x;
    finger->y = tf->y;
    finger->pressure = tf->pressure;
    if (strcmp(action, "up") == 0) finger->active = false;
  }
  if (strcmp(action, "down") == 0) start_tone(660);
  if (strcmp(action, "down") == 0 || strcmp(action, "up") == 0) refresh_tone_held();
  if (strcmp(action, "move") == 0) {
    add_log(CAT_TOUCH, "%-4s id=%lld x=%.3f y=%.3f p=%.2f dx=%+.3f dy=%+.3f", action,
            (long long)id, tf->x, tf->y, tf->pressure, tf->dx, tf->dy);
  } else {
    add_log(CAT_TOUCH, "%-4s id=%lld x=%.3f y=%.3f p=%.2f", action, (long long)id, tf->x, tf->y,
            tf->pressure);
  }
}

static ControllerSlot *find_controller_slot(SDL_JoystickID instance) {
  for (int i = 0; i < g_controller_count; i++) {
    if (g_controllers[i].instance == instance) return &g_controllers[i];
  }
  return NULL;
}

static void open_controller(int device_index) {
  if (g_controller_count >= MAX_CONTROLLERS) return;
  SDL_JoystickID instance = SDL_JoystickGetDeviceInstanceID(device_index);
  if (instance >= 0 && find_controller_slot(instance)) return;

  if (!SDL_IsGameController(device_index)) {
    SDL_Joystick *joy = SDL_JoystickOpen(device_index);
    if (joy) {
      char guid[33];
      SDL_JoystickGetGUIDString(SDL_JoystickGetGUID(joy), guid, sizeof(guid));
      const char *name = SDL_JoystickName(joy);
      add_log(CAT_SYS, "joystick without controller mapping: %s [%s]", name ? name : "?", guid);

      /* Add a fallback mapping for the Handbeam virtual gamepad if SDL's
       * built-in database did not match it. */
      if (name && strstr(name, "Handbeam") && strncmp(guid, "030000005e0400008e020000", 24) == 0) {
        char mapping[512];
        snprintf(mapping, sizeof(mapping),
                 "%s,Handbeam Gamepad,platform:Linux,"
                 "a:b0,b:b1,x:b2,y:b3,back:b6,guide:b8,start:b7,"
                 "leftstick:b9,rightstick:b10,leftshoulder:b4,rightshoulder:b5,"
                 "lefttrigger:a2,righttrigger:a5,leftx:a0,lefty:a1,rightx:a3,righty:a4,"
                 "dpup:h0.1,dpright:h0.2,dpdown:h0.4,dpleft:h0.8,",
                 guid);
        if (SDL_GameControllerAddMapping(mapping) == 1) {
          add_log(CAT_SYS, "added fallback Handbeam controller mapping");
        }
      }
      SDL_JoystickClose(joy);
    }
  }

  if (!SDL_IsGameController(device_index)) return;

  SDL_GameController *pad = SDL_GameControllerOpen(device_index);
  if (!pad) {
    add_log(CAT_SYS, "could not open controller: %s", SDL_GetError());
    return;
  }
  SDL_Joystick *joy = SDL_GameControllerGetJoystick(pad);
  instance = SDL_JoystickInstanceID(joy);
  if (find_controller_slot(instance)) {
    SDL_GameControllerClose(pad);
    return;
  }

  ControllerSlot *slot = &g_controllers[g_controller_count++];
  slot->pad = pad;
  slot->instance = instance;
  const char *name = SDL_GameControllerName(pad);
  snprintf(slot->name, sizeof(slot->name), "%s", name ? name : "Controller");

  char guid[33];
  SDL_JoystickGetGUIDString(SDL_JoystickGetGUID(joy), guid, sizeof(guid));
  add_log(CAT_CTRL, "connected: %s (%s)", slot->name, guid);
  add_log(CAT_CTRL, "%s: buttons=%d axes=%d", slot->name, SDL_JoystickNumButtons(joy),
          SDL_JoystickNumAxes(joy));
  char *mapping = SDL_GameControllerMapping(pad);
  if (mapping) {
    printf("controller mapping: %s\n", mapping);
    fflush(stdout);
    SDL_free(mapping);
  }
  if (!g_controller || strstr(slot->name, "Handbeam")) g_controller = pad;
  update_status_texture();
  g_dirty = true;
}

static void close_controller_if_instance(SDL_JoystickID instance) {
  int index = -1;
  for (int i = 0; i < g_controller_count; i++) {
    if (g_controllers[i].instance == instance) {
      index = i;
      break;
    }
  }
  if (index < 0) return;

  SDL_GameController *pad = g_controllers[index].pad;
  char name[48];
  snprintf(name, sizeof(name), "%s", g_controllers[index].name);
  add_log(CAT_CTRL, "disconnected: %s", name);
  SDL_GameControllerClose(pad);
  if (g_controller == pad) g_controller = NULL;
  for (int i = index + 1; i < g_controller_count; i++) {
    g_controllers[i - 1] = g_controllers[i];
  }
  g_controller_count--;
  if (!g_controller && g_controller_count > 0) g_controller = g_controllers[0].pad;
  memset(g_button_held, 0, sizeof(g_button_held));
  memset(g_trigger_held, 0, sizeof(g_trigger_held));
  refresh_tone_held();
  update_status_texture();
  g_dirty = true;
}

static void handle_event(const SDL_Event *e) {
  switch (e->type) {
    case SDL_QUIT:
      g_running = 0;
      break;

    case SDL_KEYDOWN:
      if (e->key.keysym.sym == SDLK_ESCAPE) g_running = 0;
      break;

    case SDL_CONTROLLERDEVICEADDED:
      open_controller(e->cdevice.which);
      break;

    case SDL_CONTROLLERDEVICEREMOVED:
      close_controller_if_instance(e->cdevice.which);
      break;

    case SDL_CONTROLLERDEVICEREMAPPED:
      add_log(CAT_CTRL, "controller remapped");
      break;

    case SDL_JOYDEVICEADDED:
      open_controller(e->jdevice.which);
      break;

    case SDL_CONTROLLERBUTTONDOWN:
    case SDL_CONTROLLERBUTTONUP: {
      int button = e->cbutton.button;
      bool down = e->type == SDL_CONTROLLERBUTTONDOWN;
      ControllerSlot *slot = find_controller_slot(e->cbutton.which);
      if (slot) g_controller = slot->pad;
      const char *label = slot ? slot->name : "controller";
      if (button >= 0 && button < SDL_CONTROLLER_BUTTON_MAX) {
        if (down && !g_button_held[button]) {
          g_button_held[button] = true;
          start_tone(button_tone_freq(button));
        } else if (!down && g_button_held[button]) {
          g_button_held[button] = false;
        }
        refresh_tone_held();
      }
      char name[32];
      upper_copy(name, sizeof(name),
                 SDL_GameControllerGetStringForButton((SDL_GameControllerButton)button));
      add_log(CAT_CTRL, "%s: button %-10s %s", label, name, down ? "DOWN" : "UP");
      break;
    }

    case SDL_CONTROLLERAXISMOTION: {
      ControllerSlot *slot = find_controller_slot(e->caxis.which);
      if (slot) g_controller = slot->pad;
      const char *label = slot ? slot->name : "controller";
      char name[32];
      upper_copy(name, sizeof(name),
                 SDL_GameControllerGetStringForAxis((SDL_GameControllerAxis)e->caxis.axis));
      add_log(CAT_CTRL, "%s: axis %-6s value=%6d (%+.3f)", label, name, e->caxis.value,
              e->caxis.value / 32767.0f);
      int trigger = -1;
      if (e->caxis.axis == SDL_CONTROLLER_AXIS_TRIGGERLEFT) trigger = 0;
      if (e->caxis.axis == SDL_CONTROLLER_AXIS_TRIGGERRIGHT) trigger = 1;
      if (trigger >= 0) {
        bool pressed = e->caxis.value >= 16384;
        if (pressed && !g_trigger_held[trigger]) {
          g_trigger_held[trigger] = true;
          start_tone(trigger == 0 ? 330 : 392);
        } else if (!pressed && g_trigger_held[trigger]) {
          g_trigger_held[trigger] = false;
        }
        refresh_tone_held();
      }
      break;
    }

    case SDL_FINGERDOWN:
      handle_touch(&e->tfinger, "down");
      break;
    case SDL_FINGERMOTION:
      handle_touch(&e->tfinger, "move");
      break;
    case SDL_FINGERUP:
      handle_touch(&e->tfinger, "up");
      break;

    case SDL_WINDOWEVENT:
      if (e->window.event == SDL_WINDOWEVENT_EXPOSED ||
          e->window.event == SDL_WINDOWEVENT_SIZE_CHANGED ||
          e->window.event == SDL_WINDOWEVENT_SHOWN) {
        g_dirty = true;
      }
      break;

    default:
      break;
  }
}

static void draw_circle(float cx, float cy, float radius, int segments) {
  SDL_Point prev = {0, 0};
  for (int i = 0; i <= segments; i++) {
    float a = (float)i * 6.2831853f / (float)segments;
    SDL_Point p = {(int)(cx + cosf(a) * radius + 0.5f), (int)(cy + sinf(a) * radius + 0.5f)};
    if (i > 0) SDL_RenderDrawLine(g_renderer, prev.x, prev.y, p.x, p.y);
    prev = p;
  }
}

static void render(void) {
  SDL_SetRenderDrawColor(g_renderer, 8, 11, 17, 255);
  SDL_RenderClear(g_renderer);

  /* Header. */
  SDL_SetRenderDrawColor(g_renderer, 15, 23, 42, 255);
  SDL_Rect header = {0, 0, WIN_W, 48};
  SDL_RenderFillRect(g_renderer, &header);
  SDL_SetRenderDrawColor(g_renderer, 34, 211, 238, 160);
  SDL_RenderDrawLine(g_renderer, 0, 47, WIN_W, 47);

  draw_texture(g_title_tex, 16, 6);
  draw_texture(g_status_tex, 16, 29);

  /* Event log. */
  for (int i = 0; i < g_log_count; i++) {
    int idx = (g_log_head + i) % MAX_LOG_LINES;
    LogLine *line = &g_log[idx];
    if (!line->tex) {
      line->tex = make_text_texture(g_font, line->text, cat_color(line->cat), &line->w, &line->h);
    }
    if (line->tex) {
      SDL_Rect dst = {16, 56 + i * g_line_h, line->w, line->h};
      SDL_RenderCopy(g_renderer, line->tex, NULL, &dst);
    }
  }

  /* Status panel with axis meters. */
  int panel_y = 56 + MAX_LOG_LINES * g_line_h + 8;
  int panel_h = WIN_H - panel_y - 10;
  SDL_Rect panel = {12, panel_y, WIN_W - 24, panel_h};
  SDL_SetRenderDrawColor(g_renderer, 13, 17, 25, 255);
  SDL_RenderFillRect(g_renderer, &panel);
  SDL_SetRenderDrawColor(g_renderer, 30, 41, 59, 255);
  SDL_RenderDrawRect(g_renderer, &panel);

  draw_texture(g_hint_tex, 20, WIN_H - 26);

  int cell_w = (WIN_W - 44) / 2;
  int grid_y = panel_y + 16;
  for (int i = 0; i < (int)(sizeof(g_axes) / sizeof(g_axes[0])); i++) {
    AxisMeter *m = &g_axes[i];
    int col = i % 2;
    int row = i / 2;
    int x = 22 + col * cell_w;
    int y = grid_y + row * 34;

    if (m->label_tex) {
      SDL_Rect ldst = {x, y, m->label_w, m->label_h};
      SDL_RenderCopy(g_renderer, m->label_tex, NULL, &ldst);
    }

    int bx = x + 26;
    int bw = cell_w - 40;
    int bh = 12;
    SDL_Rect bar = {bx, y + 2, bw, bh};
    SDL_SetRenderDrawColor(g_renderer, 30, 41, 59, 255);
    SDL_RenderFillRect(g_renderer, &bar);

    float norm = 0.0f;
    if (g_controller) {
      Sint16 value = SDL_GameControllerGetAxis(g_controller, m->axis);
      if (m->centered) {
        norm = (float)value / 32767.0f;
      } else {
        norm = (float)value / 32767.0f;
        if (norm < 0.0f) norm = 0.0f;
        if (norm > 1.0f) norm = 1.0f;
      }
    }

    SDL_SetRenderDrawColor(g_renderer, 34, 211, 238, 255);
    if (m->centered) {
      int mid = bx + bw / 2;
      SDL_SetRenderDrawColor(g_renderer, 71, 85, 105, 255);
      SDL_RenderDrawLine(g_renderer, mid, bar.y, mid, bar.y + bh - 1);
      SDL_SetRenderDrawColor(g_renderer, 34, 211, 238, 255);
      int w = (int)(norm * (bw / 2.0f));
      SDL_Rect fill = {w >= 0 ? mid : mid + w, bar.y + 2, w >= 0 ? w : -w, bh - 4};
      SDL_RenderFillRect(g_renderer, &fill);
    } else {
      int w = (int)(norm * bw);
      SDL_Rect fill = {bx, bar.y + 2, w, bh - 4};
      SDL_RenderFillRect(g_renderer, &fill);
    }

    SDL_SetRenderDrawColor(g_renderer, 71, 85, 105, 255);
    SDL_RenderDrawRect(g_renderer, &bar);
  }

  /* Touch indicators. */
  SDL_SetRenderDrawColor(g_renderer, 34, 211, 238, 255);
  for (int i = 0; i < MAX_FINGERS; i++) {
    Finger *f = &g_fingers[i];
    if (!f->active) continue;
    float cx = f->x * WIN_W;
    float cy = f->y * WIN_H;
    draw_circle(cx, cy, 22.0f, 32);
    draw_circle(cx, cy, 4.0f, 16);
    SDL_RenderDrawLine(g_renderer, (int)cx - 28, (int)cy, (int)cx + 28, (int)cy);
    SDL_RenderDrawLine(g_renderer, (int)cx, (int)cy - 28, (int)cx, (int)cy + 28);
  }

  SDL_RenderPresent(g_renderer);
}

static const char *pick_font(bool bold) {
  static const char *regular_paths[] = {
      "/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf",
      "/usr/share/fonts/truetype/liberation/LiberationMono-Regular.ttf",
      "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
      NULL,
  };
  static const char *bold_paths[] = {
      "/usr/share/fonts/truetype/dejavu/DejaVuSansMono-Bold.ttf",
      "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
      NULL,
  };
  const char **paths = bold ? bold_paths : regular_paths;
  for (int i = 0; paths[i]; i++) {
    if (access(paths[i], R_OK) == 0) return paths[i];
  }
  return NULL;
}

static void cleanup(void) {
  for (int i = 0; i < MAX_LOG_LINES; i++) {
    if (g_log[i].tex) SDL_DestroyTexture(g_log[i].tex);
  }
  for (size_t i = 0; i < sizeof(g_axes) / sizeof(g_axes[0]); i++) {
    if (g_axes[i].label_tex) SDL_DestroyTexture(g_axes[i].label_tex);
  }
  if (g_title_tex) SDL_DestroyTexture(g_title_tex);
  if (g_hint_tex) SDL_DestroyTexture(g_hint_tex);
  if (g_status_tex) SDL_DestroyTexture(g_status_tex);
  if (g_audio_device) {
    SDL_CloseAudioDevice(g_audio_device);
    g_audio_device = 0;
  }
  for (int i = 0; i < g_controller_count; i++) {
    if (g_controllers[i].pad) SDL_GameControllerClose(g_controllers[i].pad);
  }
  g_controller_count = 0;
  g_controller = NULL;
  if (g_font) TTF_CloseFont(g_font);
  if (g_font_small) TTF_CloseFont(g_font_small);
  if (g_font_bold) TTF_CloseFont(g_font_bold);
  if (g_renderer) SDL_DestroyRenderer(g_renderer);
  if (g_window) SDL_DestroyWindow(g_window);
  TTF_Quit();
  SDL_Quit();
}

int main(int argc, char **argv) {
  (void)argc;
  (void)argv;

  signal(SIGINT, on_signal);
  signal(SIGTERM, on_signal);

  SDL_SetHint(SDL_HINT_TOUCH_MOUSE_EVENTS, "0");
  SDL_SetHint(SDL_HINT_MOUSE_TOUCH_EVENTS, "0");
  SDL_SetHint(SDL_HINT_JOYSTICK_ALLOW_BACKGROUND_EVENTS, "1");

  SDL_SetMainReady();
  if (SDL_Init(SDL_INIT_VIDEO | SDL_INIT_GAMECONTROLLER | SDL_INIT_EVENTS) != 0) {
    fprintf(stderr, "SDL_Init failed: %s\n", SDL_GetError());
    return 1;
  }
  if (TTF_Init() != 0) {
    fprintf(stderr, "TTF_Init failed: %s\n", TTF_GetError());
    SDL_Quit();
    return 1;
  }

  const char *regular = pick_font(false);
  const char *bold = pick_font(true);
  if (!regular) {
    fprintf(stderr, "no readable monospace TTF font found\n");
    TTF_Quit();
    SDL_Quit();
    return 1;
  }
  if (!bold) bold = regular;

  g_window = SDL_CreateWindow("Handbeam SDL Input Test", SDL_WINDOWPOS_CENTERED,
                              SDL_WINDOWPOS_CENTERED, WIN_W, WIN_H,
                              SDL_WINDOW_RESIZABLE | SDL_WINDOW_ALLOW_HIGHDPI);
  if (!g_window) {
    fprintf(stderr, "SDL_CreateWindow failed: %s\n", SDL_GetError());
    cleanup();
    return 1;
  }

  g_renderer = SDL_CreateRenderer(g_window, -1,
                                  SDL_RENDERER_ACCELERATED | SDL_RENDERER_PRESENTVSYNC);
  if (g_renderer) {
    g_renderer_is_accelerated = 1;
  } else {
    g_renderer = SDL_CreateRenderer(g_window, -1, 0);
  }
  if (!g_renderer) {
    fprintf(stderr, "SDL_CreateRenderer failed: %s\n", SDL_GetError());
    cleanup();
    return 1;
  }
  SDL_RenderSetLogicalSize(g_renderer, WIN_W, WIN_H);
  SDL_SetRenderDrawBlendMode(g_renderer, SDL_BLENDMODE_BLEND);

  g_font = TTF_OpenFont(regular, 13);
  g_font_small = TTF_OpenFont(regular, 12);
  g_font_bold = TTF_OpenFont(bold, 19);
  if (!g_font || !g_font_small || !g_font_bold) {
    fprintf(stderr, "TTF_OpenFont failed: %s\n", TTF_GetError());
    cleanup();
    return 1;
  }
  g_line_h = TTF_FontLineSkip(g_font);

  g_title_tex = make_text_texture(g_font_bold, "Handbeam SDL Input Test",
                                  (SDL_Color){241, 245, 249, 255}, &g_title_w, &g_title_h);
  g_hint_tex = make_text_texture(g_font_small, "ESC quits - buttons play tone - events print to stdout",
                                 (SDL_Color){100, 116, 139, 255}, &g_hint_w, &g_hint_h);
  for (size_t i = 0; i < sizeof(g_axes) / sizeof(g_axes[0]); i++) {
    g_axes[i].label_tex = make_text_texture(g_font, g_axes[i].label,
                                            (SDL_Color){148, 163, 184, 255},
                                            &g_axes[i].label_w, &g_axes[i].label_h);
  }
  update_status_texture();
  init_audio();

  SDL_GameControllerEventState(SDL_ENABLE);
  SDL_JoystickEventState(SDL_ENABLE);

  const char *video_driver = SDL_GetCurrentVideoDriver();
  SDL_RendererInfo rinfo;
  const char *renderer_name = "unknown";
  if (SDL_GetRendererInfo(g_renderer, &rinfo) == 0 && rinfo.name) renderer_name = rinfo.name;
  add_log(CAT_SYS, "SDL %d.%d.%d video=%s renderer=%s%s", SDL_MAJOR_VERSION, SDL_MINOR_VERSION,
          SDL_PATCHLEVEL, video_driver ? video_driver : "?", renderer_name,
          g_renderer_is_accelerated ? "" : " (software)");

  int touch_devices = SDL_GetNumTouchDevices();
  add_log(CAT_SYS, "touch devices=%d joysticks=%d", touch_devices, SDL_NumJoysticks());

  for (int i = 0; i < SDL_NumJoysticks(); i++) {
    open_controller(i);
  }

  while (g_running) {
    if (g_dirty) {
      render();
      g_dirty = false;
    }
    SDL_Event e;
    if (!SDL_WaitEventTimeout(&e, 50)) continue;
    do {
      handle_event(&e);
    } while (SDL_PollEvent(&e));
  }

  cleanup();
  return 0;
}
