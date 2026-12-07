/* The private C ABI between the Go package go-librio/shim and src/lib.rs.
   Only this repository uses it; it changes with RIO_GO_ABI_VERSION.

   A rio_go_terminal is not safe for concurrent use: the caller
   serializes every call on one terminal. Nothing here calls back into
   the caller. */
#ifndef RIO_GO_H
#define RIO_GO_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#define RIO_GO_ABI_VERSION 1

/* Color kinds. */
#define RIO_GO_COLOR_NAMED 0
#define RIO_GO_COLOR_INDEXED 1
#define RIO_GO_COLOR_RGB 2
#define RIO_GO_COLOR_NONE 3

/* Style flags: the bits of rio-vt's StyleFlags. */
#define RIO_GO_STYLE_INVERSE (1u << 0)
#define RIO_GO_STYLE_BOLD (1u << 1)
#define RIO_GO_STYLE_ITALIC (1u << 2)
#define RIO_GO_STYLE_DIM (1u << 3)
#define RIO_GO_STYLE_HIDDEN (1u << 4)
#define RIO_GO_STYLE_STRIKEOUT (1u << 5)
#define RIO_GO_STYLE_UNDERLINE (1u << 6)
#define RIO_GO_STYLE_DOUBLE_UNDERLINE (1u << 7)
#define RIO_GO_STYLE_UNDERCURL (1u << 8)
#define RIO_GO_STYLE_DOTTED_UNDERLINE (1u << 9)
#define RIO_GO_STYLE_DASHED_UNDERLINE (1u << 10)
#define RIO_GO_STYLE_SLOW_BLINK (1u << 11)
#define RIO_GO_STYLE_RAPID_BLINK (1u << 12)

/* Cell widths. */
#define RIO_GO_CELL_WIDTH_NARROW 0
#define RIO_GO_CELL_WIDTH_WIDE 1
#define RIO_GO_CELL_WIDTH_SPACER 2
#define RIO_GO_CELL_WIDTH_LEADING_SPACER 3

/* Cell flags. */
#define RIO_GO_CELL_FLAG_WRAPLINE (1u << 0)
#define RIO_GO_CELL_FLAG_CLUSTER (1u << 1)
#define RIO_GO_CELL_FLAG_UNDERLINE_COLOR (1u << 2)
#define RIO_GO_CELL_FLAG_HYPERLINK (1u << 3)

/* Cursor shapes. */
#define RIO_GO_CURSOR_BLOCK 0
#define RIO_GO_CURSOR_UNDERLINE 1
#define RIO_GO_CURSOR_BEAM 2
#define RIO_GO_CURSOR_HIDDEN 3

/* Keys. */
#define RIO_GO_KEY_CHAR 0
#define RIO_GO_KEY_ENTER 1
#define RIO_GO_KEY_TAB 2
#define RIO_GO_KEY_BACKSPACE 3
#define RIO_GO_KEY_ESCAPE 4
#define RIO_GO_KEY_UP 5
#define RIO_GO_KEY_DOWN 6
#define RIO_GO_KEY_LEFT 7
#define RIO_GO_KEY_RIGHT 8
#define RIO_GO_KEY_HOME 9
#define RIO_GO_KEY_END 10
#define RIO_GO_KEY_PAGE_UP 11
#define RIO_GO_KEY_PAGE_DOWN 12
#define RIO_GO_KEY_INSERT 13
#define RIO_GO_KEY_DELETE 14
#define RIO_GO_KEY_F 15
#define RIO_GO_KEY_NONE 16
#define RIO_GO_KEY_CAPS_LOCK 17
#define RIO_GO_KEY_SHIFT_LEFT 18
#define RIO_GO_KEY_SHIFT_RIGHT 19
#define RIO_GO_KEY_CONTROL_LEFT 20
#define RIO_GO_KEY_CONTROL_RIGHT 21
#define RIO_GO_KEY_ALT_LEFT 22
#define RIO_GO_KEY_ALT_RIGHT 23
#define RIO_GO_KEY_SUPER_LEFT 24
#define RIO_GO_KEY_SUPER_RIGHT 25
/* A numpad key; the code point is its symbol: '0'-'9', '.', '/', '*',
   '-', '+', '=', or '\r' for Enter. */
#define RIO_GO_KEY_KEYPAD 26

#define RIO_GO_KEY_ACTION_PRESS 0
#define RIO_GO_KEY_ACTION_REPEAT 1
#define RIO_GO_KEY_ACTION_RELEASE 2

#define RIO_GO_MOD_SHIFT (1u << 0)
#define RIO_GO_MOD_CTRL (1u << 1)
#define RIO_GO_MOD_ALT (1u << 2)
#define RIO_GO_MOD_SUPER (1u << 3)

#define RIO_GO_SELECTION_SIMPLE 0
#define RIO_GO_SELECTION_WORD 1
#define RIO_GO_SELECTION_LINE 2
#define RIO_GO_SELECTION_BLOCK 3

/* Event kinds. */
#define RIO_GO_EVENT_TITLE 0
#define RIO_GO_EVENT_BELL 1
#define RIO_GO_EVENT_CURSOR_BLINK 2
#define RIO_GO_EVENT_PROGRESS 3
#define RIO_GO_EVENT_COMMAND_FINISHED 4
#define RIO_GO_EVENT_NOTIFICATION 5
#define RIO_GO_EVENT_CLIPBOARD 6
#define RIO_GO_EVENT_CLOSED 7

#define RIO_GO_CLIPBOARD_SYSTEM 0
#define RIO_GO_CLIPBOARD_SELECTION 1

/* UTF-8 bytes owned by the library; free with rio_go_string_free. ptr is
   NULL for "no string". Not NUL-terminated. */
typedef struct {
  char *ptr;
  size_t len;
} rio_go_string;

typedef struct {
  uint8_t kind;
  /* The named-color id or the palette index. */
  uint16_t value;
  /* The color resolved with Rio's default palette and the colors the
     program set (OSC 4, 10, 11). */
  uint8_t r, g, b;
} rio_go_color;

typedef struct {
  /* The base character; ' ' for a blank cell. */
  uint32_t codepoint;
  rio_go_color fg, bg;
  /* Kind RIO_GO_COLOR_NONE unless RIO_GO_CELL_FLAG_UNDERLINE_COLOR. */
  rio_go_color underline;
  uint16_t style;
  uint8_t width;
  uint8_t flags;
} rio_go_cell;

typedef struct {
  uint16_t columns, rows;
  uint16_t cursor_row, cursor_col;
  uint8_t cursor_shape;
  bool alt_screen;
  bool has_selection;
  bool selection_block;
  uint16_t selection_start_row, selection_start_col;
  uint16_t selection_end_row, selection_end_col;
  uint64_t display_offset;
} rio_go_frame;

typedef struct {
  /* Lines count from the top of the scrollback. The end is inclusive. */
  uint64_t start_line;
  uint16_t start_col;
  uint64_t end_line;
  uint16_t end_col;
} rio_go_match;

typedef struct {
  uint32_t kind;
  /* Title, notification title, or clipboard text. */
  rio_go_string text;
  /* Subtitle (ptr NULL when none) or notification body. */
  rio_go_string text2;
  /* Progress state, exit status (when has_status), or clipboard kind. */
  int32_t a;
  /* Progress value. */
  uint32_t b;
  bool has_status;
  /* Command duration in nanoseconds. */
  uint64_t duration_ns;
} rio_go_event;

typedef struct rio_go_terminal rio_go_terminal;

uint32_t rio_go_abi_version(void);

/* NULL on failure, with the message in *err (free it). */
rio_go_terminal *rio_go_new(uint16_t columns, uint16_t rows,
                            uint16_t pixel_width, uint16_t pixel_height,
                            size_t scrollback, rio_go_string *err);
void rio_go_free(rio_go_terminal *t);
void rio_go_string_free(rio_go_string s);

/* Program output into the emulator. */
void rio_go_write(rio_go_terminal *t, const uint8_t *bytes, size_t len);
void rio_go_resize(rio_go_terminal *t, uint16_t columns, uint16_t rows,
                   uint16_t pixel_width, uint16_t pixel_height);

/* Bytes for the program, in order. */
size_t rio_go_output_len(const rio_go_terminal *t);
size_t rio_go_read_output(rio_go_terminal *t, uint8_t *buf, size_t cap);

/* Take the queued events; free with rio_go_events_free. */
rio_go_event *rio_go_take_events(rio_go_terminal *t, size_t *len);
void rio_go_events_free(rio_go_event *events, size_t len);

/* Snapshot: update, read, then reset the dirty rows. */
void rio_go_update(rio_go_terminal *t, rio_go_frame *frame);
/* Fills up to cap cells of row; returns how many it filled. */
size_t rio_go_row_cells(const rio_go_terminal *t, uint16_t row,
                        rio_go_cell *cells, size_t cap);
bool rio_go_row_dirty(const rio_go_terminal *t, uint16_t row);
void rio_go_reset_dirty(rio_go_terminal *t);
/* The full text of a cell with a cluster. */
rio_go_string rio_go_cell_text(const rio_go_terminal *t, uint16_t row,
                               uint16_t col);
rio_go_string rio_go_link_at(const rio_go_terminal *t, uint16_t row,
                             uint16_t col);

/* Input for the program. */
/* Typed text, as it is. */
void rio_go_send(rio_go_terminal *t, const char *text, size_t len);
bool rio_go_key(rio_go_terminal *t, uint32_t action, uint32_t key,
                uint32_t codepoint, uint8_t function_key, uint8_t mods,
                uint8_t consumed_mods, bool composing, const char *text,
                size_t text_len);
void rio_go_paste(rio_go_terminal *t, const char *text, size_t len);
bool rio_go_paste_is_safe(const rio_go_terminal *t, const char *text,
                          size_t len);
void rio_go_set_focus(rio_go_terminal *t, bool focused);
/* Bit 0 mouse reporting, 1 app cursor, 2 alt screen, 3 bracketed paste. */
uint32_t rio_go_mode_bits(const rio_go_terminal *t);

void rio_go_scroll(rio_go_terminal *t, int32_t lines);
bool rio_go_scroll_wheel(rio_go_terminal *t, int32_t lines, uint16_t col,
                         uint16_t row, uint8_t mods);
bool rio_go_mouse_button(rio_go_terminal *t, uint16_t col, uint16_t row,
                         uint8_t button, bool pressed, uint8_t mods);
bool rio_go_mouse_motion(rio_go_terminal *t, uint16_t col, uint16_t row,
                         uint8_t button, uint8_t mods);

/* Rows below the viewport and columns past it are clamped to its last row
   and column. */
void rio_go_selection_begin(rio_go_terminal *t, int32_t row, uint16_t col,
                            uint8_t kind, bool right_half);
void rio_go_selection_update(rio_go_terminal *t, int32_t row, uint16_t col,
                             bool right_half);
void rio_go_selection_clear(rio_go_terminal *t);
rio_go_string rio_go_selection_text(const rio_go_terminal *t);

uint64_t rio_go_history_size(const rio_go_terminal *t);
rio_go_string rio_go_dump(const rio_go_terminal *t);
rio_go_string rio_go_serialize(const rio_go_terminal *t);

/* Writes up to cap of at most max matches into out and returns how many
   there are, which can be more than cap. -1 for an invalid pattern, with
   the message in *err (free it). */
int64_t rio_go_search(const rio_go_terminal *t, const char *pattern,
                      size_t pattern_len, size_t max, rio_go_match *out,
                      size_t cap, rio_go_string *err);

#endif
