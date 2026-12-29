/*
 * SDL2 input lag test for Handbeam.
 *
 * Draws a bright ball sweeping left to right across a bar. Whenever a
 * controller button is pressed, measures the time since the ball crossed the
 * marked center of the bar and shows/logs the result.
 */

#define _GNU_SOURCE

#include <SDL.h>

#include <ctype.h>
#include <math.h>
#include <signal.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#define WIN_W 640
#define WIN_H 480
#define MAX_CONTROLLERS 8

#define SWEEP_SECONDS 4.0
#define IGNORE_EARLY_MS (-250.0)
#define SAMPLE_HISTORY 5

#define BAR_X 40
#define BAR_Y 120
#define BAR_W 560
#define BAR_H 46
#define CENTER_X (BAR_X + BAR_W / 2)
#define BALL_Y (BAR_Y + BAR_H / 2)
#define BALL_OUTER_R 16
#define BALL_INNER_R 12
#define BALL_MIN_X (BAR_X + BALL_OUTER_R + 3)
#define BALL_MAX_X (BAR_X + BAR_W - BALL_OUTER_R - 3)
#define FONT_CELL_W 6
#define FONT_GLYPH_H 7

static const SDL_Color COL_BG = {8, 11, 17, 255};
static const SDL_Color COL_HEADER = {15, 23, 42, 255};
static const SDL_Color COL_PANEL = {13, 17, 25, 255};
static const SDL_Color COL_TRACK = {17, 24, 39, 255};
static const SDL_Color COL_BORDER = {30, 41, 59, 255};
static const SDL_Color COL_TEXT = {241, 245, 249, 255};
static const SDL_Color COL_MUTED = {148, 163, 184, 255};
static const SDL_Color COL_DIM = {100, 116, 139, 255};
static const SDL_Color COL_CYAN = {34, 211, 238, 255};
static const SDL_Color COL_AMBER = {251, 191, 36, 255};
static const SDL_Color COL_BALL_OUTER = {234, 88, 12, 255};
static const SDL_Color COL_BALL_INNER = {253, 224, 71, 255};

typedef struct {
  char ch;
  uint8_t rows[FONT_GLYPH_H];
} Glyph;

/* Compact 5x7 uppercase bitmap font. Lowercase input is folded to uppercase. */
static const Glyph g_glyphs[] = {
    {' ', {0, 0, 0, 0, 0, 0, 0}},
    {'!', {0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b00000, 0b00100}},
    {'(', {0b00010, 0b00100, 0b01000, 0b01000, 0b01000, 0b00100, 0b00010}},
    {')', {0b01000, 0b00100, 0b00010, 0b00010, 0b00010, 0b00100, 0b01000}},
    {'+', {0b00000, 0b00100, 0b00100, 0b11111, 0b00100, 0b00100, 0b00000}},
    {',', {0b00000, 0b00000, 0b00000, 0b00000, 0b00110, 0b00100, 0b01000}},
    {'-', {0b00000, 0b00000, 0b00000, 0b11111, 0b00000, 0b00000, 0b00000}},
    {'.', {0b00000, 0b00000, 0b00000, 0b00000, 0b00000, 0b00110, 0b00110}},
    {'/', {0b00001, 0b00001, 0b00010, 0b00100, 0b01000, 0b10000, 0b10000}},
    {'0', {0b01110, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110}},
    {'1', {0b00100, 0b01100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110}},
    {'2', {0b01110, 0b10001, 0b00001, 0b00010, 0b00100, 0b01000, 0b11111}},
    {'3', {0b11111, 0b00010, 0b00100, 0b00010, 0b00001, 0b10001, 0b01110}},
    {'4', {0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010}},
    {'5', {0b11111, 0b10000, 0b11110, 0b00001, 0b00001, 0b10001, 0b01110}},
    {'6', {0b00110, 0b01000, 0b10000, 0b11110, 0b10001, 0b10001, 0b01110}},
    {'7', {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000}},
    {'8', {0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110}},
    {'9', {0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00010, 0b01100}},
    {':', {0b00000, 0b00110, 0b00110, 0b00000, 0b00110, 0b00110, 0b00000}},
    {'<', {0b00010, 0b00100, 0b01000, 0b10000, 0b01000, 0b00100, 0b00010}},
    {'=', {0b00000, 0b00000, 0b11111, 0b00000, 0b11111, 0b00000, 0b00000}},
    {'>', {0b01000, 0b00100, 0b00010, 0b00001, 0b00010, 0b00100, 0b01000}},
    {'?', {0b01110, 0b10001, 0b00001, 0b00010, 0b00100, 0b00000, 0b00100}},
    {'A', {0b01110, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001}},
    {'B', {0b11110, 0b10001, 0b10001, 0b11110, 0b10001, 0b10001, 0b11110}},
    {'C', {0b01110, 0b10001, 0b10000, 0b10000, 0b10000, 0b10001, 0b01110}},
    {'D', {0b11110, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b11110}},
    {'E', {0b11111, 0b10000, 0b10000, 0b11110, 0b10000, 0b10000, 0b11111}},
    {'F', {0b11111, 0b10000, 0b10000, 0b11110, 0b10000, 0b10000, 0b10000}},
    {'G', {0b01110, 0b10001, 0b10000, 0b10111, 0b10001, 0b10001, 0b01111}},
    {'H', {0b10001, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001}},
    {'I', {0b01110, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110}},
    {'J', {0b00111, 0b00010, 0b00010, 0b00010, 0b00010, 0b10010, 0b01100}},
    {'K', {0b10001, 0b10010, 0b10100, 0b11000, 0b10100, 0b10010, 0b10001}},
    {'L', {0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b11111}},
    {'M', {0b10001, 0b11011, 0b10101, 0b10101, 0b10001, 0b10001, 0b10001}},
    {'N', {0b10001, 0b11001, 0b10101, 0b10011, 0b10001, 0b10001, 0b10001}},
    {'O', {0b01110, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110}},
    {'P', {0b11110, 0b10001, 0b10001, 0b11110, 0b10000, 0b10000, 0b10000}},
    {'Q', {0b01110, 0b10001, 0b10001, 0b10001, 0b10101, 0b10010, 0b01101}},
    {'R', {0b11110, 0b10001, 0b10001, 0b11110, 0b10100, 0b10010, 0b10001}},
    {'S', {0b01111, 0b10000, 0b10000, 0b01110, 0b00001, 0b00001, 0b11110}},
    {'T', {0b11111, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100}},
    {'U', {0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110}},
    {'V', {0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01010, 0b00100}},
    {'W', {0b10001, 0b10001, 0b10001, 0b10101, 0b10101, 0b10101, 0b01010}},
    {'X', {0b10001, 0b10001, 0b01010, 0b00100, 0b01010, 0b10001, 0b10001}},
    {'Y', {0b10001, 0b10001, 0b01010, 0b00100, 0b00100, 0b00100, 0b00100}},
    {'Z', {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b10000, 0b11111}},
    {'[', {0b01110, 0b01000, 0b01000, 0b01000, 0b01000, 0b01000, 0b01110}},
    {']', {0b01110, 0b00010, 0b00010, 0b00010, 0b00010, 0b00010, 0b01110}},
    {'_', {0b00000, 0b00000, 0b00000, 0b00000, 0b00000, 0b00000, 0b11111}},
};
#define GLYPH_COUNT ((int)(sizeof(g_glyphs) / sizeof(g_glyphs[0])))
#define GLYPH_ATLAS_W (GLYPH_COUNT * FONT_CELL_W)

static int8_t g_glyph_index[128];

typedef struct {
  SDL_GameController *pad;
  SDL_JoystickID instance;
  char name[64];
} ControllerSlot;

static volatile sig_atomic_t g_running = 1;

static SDL_Window *g_window = NULL;
static SDL_Renderer *g_renderer = NULL;
static SDL_Texture *g_font_tex = NULL;
static SDL_Texture *g_ui_tex = NULL;
static bool g_ui_dirty = true;
static bool g_ui_texture_target = false;

static ControllerSlot g_controllers[MAX_CONTROLLERS];
static int g_controller_count = 0;

static double g_start_time = 0.0;
static double g_center0 = 0.0;

static int g_sample_count = 0;
static double g_last_ms = 0.0;
static double g_sum_ms = 0.0;
static double g_min_ms = 0.0;
static double g_max_ms = 0.0;
static double g_history[SAMPLE_HISTORY];
static int g_history_count = 0;

static void on_signal(int sig) {
  (void)sig;
  g_running = 0;
}

static double mono_now(void) {
  struct timespec ts;
  clock_gettime(CLOCK_MONOTONIC, &ts);
  return (double)ts.tv_sec + (double)ts.tv_nsec / 1000000000.0;
}

static void log_line(const char *fmt, ...) {
  va_list ap;
  va_start(ap, fmt);
  vfprintf(stdout, fmt, ap);
  va_end(ap);
  fputc('\n', stdout);
  fflush(stdout);
}

static void init_glyph_lookup(void) {
  for (int i = 0; i < 128; i++) g_glyph_index[i] = -1;
  for (int i = 0; i < GLYPH_COUNT; i++) {
    unsigned char c = (unsigned char)g_glyphs[i].ch;
    if (c < 128) g_glyph_index[c] = (int8_t)i;
  }
}

static int glyph_index_for(char c) {
  unsigned char u = (unsigned char)toupper((unsigned char)c);
  int idx = (u < 128) ? g_glyph_index[u] : -1;
  if (idx < 0) idx = g_glyph_index['?'];
  return idx < 0 ? 0 : idx;
}

static SDL_Texture *create_font_texture(void) {
  SDL_Surface *surf =
      SDL_CreateRGBSurfaceWithFormat(0, GLYPH_ATLAS_W, FONT_GLYPH_H, 32, SDL_PIXELFORMAT_RGBA32);
  if (!surf) return NULL;
  SDL_FillRect(surf, NULL, SDL_MapRGBA(surf->format, 0, 0, 0, 0));
  Uint32 white = SDL_MapRGBA(surf->format, 255, 255, 255, 255);
  for (int gi = 0; gi < GLYPH_COUNT; gi++) {
    for (int row = 0; row < FONT_GLYPH_H; row++) {
      uint8_t bits = g_glyphs[gi].rows[row];
      for (int col = 0; col < 5; col++) {
        if (bits & (uint8_t)(1u << (4 - col))) {
          SDL_Rect px = {gi * FONT_CELL_W + col, row, 1, 1};
          SDL_FillRect(surf, &px, white);
        }
      }
    }
  }
  SDL_Texture *tex = SDL_CreateTextureFromSurface(g_renderer, surf);
  SDL_FreeSurface(surf);
  if (tex) {
    SDL_SetTextureBlendMode(tex, SDL_BLENDMODE_BLEND);
#if SDL_VERSION_ATLEAST(2, 0, 12)
    SDL_SetTextureScaleMode(tex, SDL_ScaleModeNearest);
#endif
  }
  return tex;
}

static int text_width(const char *s, int scale) {
  int n = (int)strlen(s);
  if (n <= 0) return 0;
  return (n * FONT_CELL_W - 1) * scale;
}

static void draw_text(const char *s, int x, int y, int scale, SDL_Color color) {
  if (!g_font_tex || !s) return;
  SDL_SetTextureColorMod(g_font_tex, color.r, color.g, color.b);
  SDL_SetTextureAlphaMod(g_font_tex, color.a);
  int cursor = x;
  for (const unsigned char *p = (const unsigned char *)s; *p; p++) {
    if (*p != ' ') {
      int idx = glyph_index_for((char)*p);
      SDL_Rect src = {idx * FONT_CELL_W, 0, 5, FONT_GLYPH_H};
      SDL_Rect dst = {cursor, y, 5 * scale, FONT_GLYPH_H * scale};
      SDL_RenderCopy(g_renderer, g_font_tex, &src, &dst);
    }
    cursor += FONT_CELL_W * scale;
  }
}

static void draw_text_centered(const char *s, int cx, int y, int scale, SDL_Color color) {
  draw_text(s, cx - text_width(s, scale) / 2, y, scale, color);
}

static void fill_rect(int x, int y, int w, int h, SDL_Color color) {
  SDL_SetRenderDrawColor(g_renderer, color.r, color.g, color.b, color.a);
  SDL_Rect r = {x, y, w, h};
  SDL_RenderFillRect(g_renderer, &r);
}

static void draw_box(int x, int y, int w, int h, int border, SDL_Color outer, SDL_Color inner) {
  fill_rect(x, y, w, h, outer);
  fill_rect(x + border, y + border, w - border * 2, h - border * 2, inner);
}

static void draw_filled_circle(int cx, int cy, int r, SDL_Color color) {
  SDL_SetRenderDrawColor(g_renderer, color.r, color.g, color.b, color.a);
  for (int dy = -r; dy <= r; dy++) {
    int dx = (int)sqrt((double)(r * r - dy * dy));
    SDL_Rect row = {cx - dx, cy + dy, dx * 2 + 1, 1};
    SDL_RenderFillRect(g_renderer, &row);
  }
}

static void format_controller_status(char *dst, size_t len) {
  if (g_controller_count == 0) {
    snprintf(dst, len, "CONTROLLER: NONE - WAITING");
    return;
  }
  if (g_controller_count == 1) {
    snprintf(dst, len, "CONTROLLER: %s", g_controllers[0].name);
    return;
  }
  int used = snprintf(dst, len, "CONTROLLERS: %s", g_controllers[0].name);
  for (int i = 1; i < g_controller_count && used > 0 && (size_t)used < len; i++) {
    used += snprintf(dst + used, len - (size_t)used, ", %s", g_controllers[i].name);
  }
}

static void draw_ui_contents(void) {
  SDL_SetRenderDrawColor(g_renderer, COL_BG.r, COL_BG.g, COL_BG.b, COL_BG.a);
  SDL_RenderClear(g_renderer);

  /* Header. */
  fill_rect(0, 0, WIN_W, 52, COL_HEADER);
  fill_rect(0, 51, WIN_W, 1, COL_CYAN);
  draw_text("HAND BEAM INPUT LAG TEST", 16, 5, 2, COL_TEXT);

  char status[256];
  format_controller_status(status, sizeof(status));
  int status_scale = text_width(status, 2) > WIN_W - 32 ? 1 : 2;
  draw_text(status, 16, 24, status_scale, COL_MUTED);

  draw_text_centered("PRESS ANY CONTROLLER BUTTON AT CENTER MARK", WIN_W / 2, 62, 2, COL_TEXT);
  draw_text_centered("CENTER", WIN_W / 2, 88, 2, COL_CYAN);

  /* Bar track and center marker. */
  draw_box(BAR_X, BAR_Y, BAR_W, BAR_H, 2, COL_BORDER, COL_TRACK);
  fill_rect(CENTER_X - 2, 104, 4, 78, COL_CYAN);

  /* Result panel. */
  draw_box(20, 192, WIN_W - 40, 208, 2, COL_BORDER, COL_PANEL);

  draw_text("LAST LAG", 44, 206, 2, COL_AMBER);
  draw_text("AVERAGE", 340, 206, 2, COL_CYAN);

  char buf[256];
  if (g_sample_count > 0) {
    snprintf(buf, sizeof(buf), "%.0f MS", g_last_ms);
    draw_text(buf, 44, 226, 4, COL_AMBER);
    double avg = g_sum_ms / (double)g_sample_count;
    snprintf(buf, sizeof(buf), "%.0f MS", avg);
    draw_text(buf, 340, 226, 4, COL_CYAN);
  } else {
    draw_text("--- MS", 44, 226, 4, COL_DIM);
    draw_text("--- MS", 340, 226, 4, COL_DIM);
  }

  fill_rect(40, 268, WIN_W - 80, 1, COL_BORDER);

  if (g_sample_count > 0) {
    snprintf(buf, sizeof(buf), "MIN %.0f MS   MAX %.0f MS   SAMPLES %d", g_min_ms, g_max_ms,
             g_sample_count);
  } else {
    snprintf(buf, sizeof(buf), "MIN --- MS   MAX --- MS   SAMPLES 0");
  }
  draw_text(buf, 44, 280, 2, COL_TEXT);

  int used = snprintf(buf, sizeof(buf), "LAST 5:");
  if (g_history_count == 0) {
    used += snprintf(buf + used, sizeof(buf) - (size_t)used, " -");
  } else {
    for (int i = 0; i < g_history_count && used > 0 && (size_t)used < sizeof(buf); i++) {
      used += snprintf(buf + used, sizeof(buf) - (size_t)used, " %.0f", g_history[i]);
    }
  }
  draw_text(buf, 44, 306, 2, g_history_count > 0 ? COL_MUTED : COL_DIM);

  if (g_sample_count == 0) {
    draw_text_centered("WAITING FOR FIRST BUTTON PRESS...", WIN_W / 2, 332, 2, COL_MUTED);
  } else {
    draw_text_centered("LAG = CENTER CROSSING TO BUTTON EVENT", WIN_W / 2, 332, 2, COL_MUTED);
  }

  draw_text_centered("LAG INCLUDES VIDEO STREAM + INPUT + REACTION TIME", WIN_W / 2, 358, 1,
                     COL_DIM);
  draw_text_centered("NEGATIVE LAG MEANS BUTTON ARRIVED BEFORE THE CROSSING", WIN_W / 2, 372, 1,
                     COL_DIM);

  draw_text_centered("ESC QUITS", WIN_W / 2, 434, 2, COL_DIM);
}

static void rebuild_ui_texture(void) {
  if (!g_ui_texture_target || !g_ui_tex) return;
  SDL_SetRenderTarget(g_renderer, g_ui_tex);
  draw_ui_contents();
  SDL_SetRenderTarget(g_renderer, NULL);
}

static void render(double now) {
  if (g_ui_dirty) {
    rebuild_ui_texture();
    g_ui_dirty = false;
  }

  SDL_SetRenderDrawColor(g_renderer, COL_BG.r, COL_BG.g, COL_BG.b, COL_BG.a);
  SDL_RenderClear(g_renderer);

  if (g_ui_texture_target && g_ui_tex) {
    SDL_RenderCopy(g_renderer, g_ui_tex, NULL, NULL);
  } else {
    draw_ui_contents();
  }

  double cycle = fmod(now - g_start_time, SWEEP_SECONDS);
  if (cycle < 0.0) cycle += SWEEP_SECONDS;
  double frac = cycle / SWEEP_SECONDS;
  int bx = (int)lround((double)BALL_MIN_X + frac * (double)(BALL_MAX_X - BALL_MIN_X));
  draw_filled_circle(bx, BALL_Y, BALL_OUTER_R, COL_BALL_OUTER);
  draw_filled_circle(bx, BALL_Y, BALL_INNER_R, COL_BALL_INNER);

  SDL_RenderPresent(g_renderer);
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
        if (SDL_GameControllerAddMapping(mapping) >= 0) {
          log_line("controller mapping added for %s", name);
        }
      }
      SDL_JoystickClose(joy);
    }
  }

  if (!SDL_IsGameController(device_index)) return;

  SDL_GameController *pad = SDL_GameControllerOpen(device_index);
  if (!pad) {
    log_line("could not open controller: %s", SDL_GetError());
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
  const char *joy_name = SDL_JoystickName(joy);
  const char *gc_name = SDL_GameControllerName(pad);
  const char *name = (joy_name && joy_name[0]) ? joy_name : gc_name;
  snprintf(slot->name, sizeof(slot->name), "%s", name ? name : "Controller");

  char guid[33];
  SDL_JoystickGetGUIDString(SDL_JoystickGetGUID(joy), guid, sizeof(guid));
  log_line("controller connected: %s [%s]", slot->name, guid);
  g_ui_dirty = true;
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
  char name[64];
  snprintf(name, sizeof(name), "%s", g_controllers[index].name);
  log_line("controller disconnected: %s", name);
  SDL_GameControllerClose(pad);
  for (int i = index + 1; i < g_controller_count; i++) {
    g_controllers[i - 1] = g_controllers[i];
  }
  g_controller_count--;
  g_ui_dirty = true;
}

static void record_press(const char *source, const char *button) {
  double t = mono_now();
  double rel = (t - g_center0) / SWEEP_SECONDS;
  long k = lround(rel);
  if (k < 0) k = 0;
  double crossing = g_center0 + (double)k * SWEEP_SECONDS;
  double lag_ms = (t - crossing) * 1000.0;

  if (lag_ms < IGNORE_EARLY_MS) {
    log_line("ignored %s button=%s: %.1fms before center crossing (press closer to the mark)",
             source, button, -lag_ms);
    return;
  }

  g_sample_count++;
  g_last_ms = lag_ms;
  g_sum_ms += lag_ms;
  if (g_sample_count == 1) {
    g_min_ms = lag_ms;
    g_max_ms = lag_ms;
  } else {
    if (lag_ms < g_min_ms) g_min_ms = lag_ms;
    if (lag_ms > g_max_ms) g_max_ms = lag_ms;
  }

  if (g_history_count < SAMPLE_HISTORY) {
    g_history[g_history_count++] = lag_ms;
  } else {
    for (int i = 1; i < SAMPLE_HISTORY; i++) g_history[i - 1] = g_history[i];
    g_history[SAMPLE_HISTORY - 1] = lag_ms;
  }
  g_ui_dirty = true;

  double avg = g_sum_ms / (double)g_sample_count;
  log_line("sample %d: source=%s button=%s lag_ms=%.1f avg_ms=%.1f min_ms=%.1f max_ms=%.1f",
           g_sample_count, source, button, lag_ms, avg, g_min_ms, g_max_ms);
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

static void handle_event(const SDL_Event *e) {
  switch (e->type) {
    case SDL_QUIT:
      g_running = 0;
      break;

    case SDL_KEYDOWN:
      if (e->key.repeat) break;
      if (e->key.keysym.sym == SDLK_ESCAPE) {
        g_running = 0;
      } else if (e->key.keysym.sym == SDLK_SPACE || e->key.keysym.sym == SDLK_RETURN) {
        record_press("keyboard", e->key.keysym.sym == SDLK_SPACE ? "space" : "return");
      }
      break;

    case SDL_CONTROLLERDEVICEADDED:
      open_controller(e->cdevice.which);
      break;

    case SDL_CONTROLLERDEVICEREMOVED:
      close_controller_if_instance(e->cdevice.which);
      break;

    case SDL_CONTROLLERDEVICEREMAPPED:
      g_ui_dirty = true;
      break;

    case SDL_JOYDEVICEADDED:
      open_controller(e->jdevice.which);
      break;

    case SDL_CONTROLLERBUTTONDOWN: {
      const char *button =
          SDL_GameControllerGetStringForButton((SDL_GameControllerButton)e->cbutton.button);
      char button_upper[32];
      upper_copy(button_upper, sizeof(button_upper), button);
      ControllerSlot *slot = find_controller_slot(e->cbutton.which);
      char source[96];
      if (slot) {
        snprintf(source, sizeof(source), "%s", slot->name);
      } else {
        snprintf(source, sizeof(source), "controller");
      }
      record_press(source, button_upper);
      break;
    }

    case SDL_WINDOWEVENT:
      if (e->window.event == SDL_WINDOWEVENT_EXPOSED ||
          e->window.event == SDL_WINDOWEVENT_SIZE_CHANGED ||
          e->window.event == SDL_WINDOWEVENT_SHOWN) {
        g_ui_dirty = true;
      }
      break;

    default:
      break;
  }
}

static void cleanup(void) {
  log_line("summary: samples=%d%s", g_sample_count, g_sample_count > 0 ? "" : " (no presses)");
  if (g_sample_count > 0) {
    log_line("summary: avg_ms=%.1f min_ms=%.1f max_ms=%.1f", g_sum_ms / (double)g_sample_count,
             g_min_ms, g_max_ms);
  }
  for (int i = 0; i < g_controller_count; i++) {
    if (g_controllers[i].pad) SDL_GameControllerClose(g_controllers[i].pad);
  }
  g_controller_count = 0;
  if (g_ui_tex) SDL_DestroyTexture(g_ui_tex);
  if (g_font_tex) SDL_DestroyTexture(g_font_tex);
  if (g_renderer) SDL_DestroyRenderer(g_renderer);
  if (g_window) SDL_DestroyWindow(g_window);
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

  g_window = SDL_CreateWindow("Handbeam Input Lag Test", SDL_WINDOWPOS_CENTERED,
                              SDL_WINDOWPOS_CENTERED, WIN_W, WIN_H,
                              SDL_WINDOW_RESIZABLE | SDL_WINDOW_ALLOW_HIGHDPI);
  if (!g_window) {
    fprintf(stderr, "SDL_CreateWindow failed: %s\n", SDL_GetError());
    cleanup();
    return 1;
  }

  g_renderer = SDL_CreateRenderer(g_window, -1, SDL_RENDERER_ACCELERATED | SDL_RENDERER_PRESENTVSYNC);
  if (!g_renderer) {
    g_renderer = SDL_CreateRenderer(g_window, -1, 0);
  }
  if (!g_renderer) {
    fprintf(stderr, "SDL_CreateRenderer failed: %s\n", SDL_GetError());
    cleanup();
    return 1;
  }
  SDL_RenderSetLogicalSize(g_renderer, WIN_W, WIN_H);
  SDL_SetRenderDrawBlendMode(g_renderer, SDL_BLENDMODE_BLEND);

  init_glyph_lookup();
  g_font_tex = create_font_texture();
  if (!g_font_tex) {
    fprintf(stderr, "failed to create bitmap font texture: %s\n", SDL_GetError());
    cleanup();
    return 1;
  }

  g_ui_tex = SDL_CreateTexture(g_renderer, SDL_PIXELFORMAT_ARGB8888, SDL_TEXTUREACCESS_TARGET, WIN_W,
                               WIN_H);
  if (g_ui_tex) {
    g_ui_texture_target = true;
    SDL_SetTextureBlendMode(g_ui_tex, SDL_BLENDMODE_NONE);
  } else {
    log_line("render target unavailable, drawing UI directly: %s", SDL_GetError());
  }

  SDL_GameControllerEventState(SDL_ENABLE);
  SDL_JoystickEventState(SDL_ENABLE);

  const char *video_driver = SDL_GetCurrentVideoDriver();
  SDL_RendererInfo rinfo;
  const char *renderer_name = "unknown";
  if (SDL_GetRendererInfo(g_renderer, &rinfo) == 0 && rinfo.name) renderer_name = rinfo.name;
  log_line("SDL %d.%d.%d video=%s renderer=%s", SDL_MAJOR_VERSION, SDL_MINOR_VERSION,
           SDL_PATCHLEVEL, video_driver ? video_driver : "?", renderer_name);

  for (int i = 0; i < SDL_NumJoysticks(); i++) {
    open_controller(i);
  }
  log_line("ready: sweep=%.1fs controllers=%d", SWEEP_SECONDS, g_controller_count);

  g_ui_dirty = true;
  g_start_time = mono_now();
  g_center0 = g_start_time + SWEEP_SECONDS * 0.5;

  while (g_running) {
    double frame_start = mono_now();
    SDL_Event e;
    while (SDL_PollEvent(&e)) {
      handle_event(&e);
    }
    double now = mono_now();
    render(now);

    double elapsed = mono_now() - frame_start;
    const double target = 1.0 / 60.0;
    if (elapsed < target) {
      double remaining = target - elapsed;
      if (remaining > 0.001) SDL_Delay((Uint32)(remaining * 1000.0));
    }
  }

  cleanup();
  return 0;
}
