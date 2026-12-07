//! The private C ABI of the Go package go-librio/shim, declared in
//! include/rio_go.h. It holds one librio surface without a pty: the Go
//! side writes the program's output in with `rio_go_write`, and the
//! bytes for the program collect in a queue that it reads.
//!
//! Every function catches panics, so none unwinds into Go. The caller
//! passes valid pointers and serializes the calls on one terminal.

#![allow(non_camel_case_types, clippy::missing_safety_doc)]

use librio::key::{Key, KeyAction, KeyEvent, Keypad, Modifiers};
use librio::{
    Action, AnsiColor, ClipboardType, ColorRgb, CursorShape, Engine, NamedColor, RenderState,
    SelectionKind, Side, Square, StyleFlags, Surface, SurfaceDelegate, SurfaceDesc, SurfaceId,
    TermColors,
};
use rio_vt::config::Colors;
use rio_vt::crosswords::search::RegexSearch;
use rio_vt::crosswords::square::Wide;
use std::collections::VecDeque;
use std::ffi::c_char;
use std::panic::{catch_unwind, AssertUnwindSafe};
use std::sync::{Arc, Mutex, MutexGuard, OnceLock};

const ABI_VERSION: u32 = 1;

const COLOR_NAMED: u8 = 0;
const COLOR_INDEXED: u8 = 1;
const COLOR_RGB: u8 = 2;
const COLOR_NONE: u8 = 3;

const CELL_FLAG_WRAPLINE: u8 = 1 << 0;
const CELL_FLAG_CLUSTER: u8 = 1 << 1;
const CELL_FLAG_UNDERLINE_COLOR: u8 = 1 << 2;
const CELL_FLAG_HYPERLINK: u8 = 1 << 3;

const CURSOR_BLOCK: u8 = 0;
const CURSOR_UNDERLINE: u8 = 1;
const CURSOR_BEAM: u8 = 2;
const CURSOR_HIDDEN: u8 = 3;

const EVENT_TITLE: u32 = 0;
const EVENT_BELL: u32 = 1;
const EVENT_CURSOR_BLINK: u32 = 2;
const EVENT_PROGRESS: u32 = 3;
const EVENT_COMMAND_FINISHED: u32 = 4;
const EVENT_NOTIFICATION: u32 = 5;
const EVENT_CLIPBOARD: u32 = 6;
const EVENT_CLOSED: u32 = 7;

// The Go package exports this as SyncTimeout.
const _: () = assert!(rio_vt::crosswords::SYNC_UPDATE_TIMEOUT.as_millis() == 1000);

// The header gives the style bits as rio-vt's StyleFlags has them.
const _: () = {
    assert!(StyleFlags::INVERSE.bits() == 1 << 0);
    assert!(StyleFlags::BOLD.bits() == 1 << 1);
    assert!(StyleFlags::ITALIC.bits() == 1 << 2);
    assert!(StyleFlags::DIM.bits() == 1 << 3);
    assert!(StyleFlags::HIDDEN.bits() == 1 << 4);
    assert!(StyleFlags::STRIKEOUT.bits() == 1 << 5);
    assert!(StyleFlags::UNDERLINE.bits() == 1 << 6);
    assert!(StyleFlags::DOUBLE_UNDERLINE.bits() == 1 << 7);
    assert!(StyleFlags::UNDERCURL.bits() == 1 << 8);
    assert!(StyleFlags::DOTTED_UNDERLINE.bits() == 1 << 9);
    assert!(StyleFlags::DASHED_UNDERLINE.bits() == 1 << 10);
    assert!(StyleFlags::SLOW_BLINK.bits() == 1 << 11);
    assert!(StyleFlags::RAPID_BLINK.bits() == 1 << 12);
};

#[repr(C)]
pub struct rio_go_string {
    ptr: *mut c_char,
    len: usize,
}

impl rio_go_string {
    const NONE: Self = Self {
        ptr: std::ptr::null_mut(),
        len: 0,
    };

    fn new(s: String) -> Self {
        // An empty Box<[u8]> has a dangling pointer such as 0x1, which Go
        // rejects as an invalid pointer when it copies a stack. Point empty
        // strings at a real static byte; rio_go_string_free skips them.
        static EMPTY: u8 = 0;
        if s.is_empty() {
            return Self {
                ptr: &EMPTY as *const u8 as *mut c_char,
                len: 0,
            };
        }
        let bytes = s.into_bytes().into_boxed_slice();
        let len = bytes.len();
        Self {
            ptr: Box::into_raw(bytes) as *mut c_char,
            len,
        }
    }

    fn from_option(s: Option<String>) -> Self {
        s.map_or(Self::NONE, Self::new)
    }
}

#[repr(C)]
#[derive(Clone, Copy, Default)]
pub struct rio_go_color {
    kind: u8,
    value: u16,
    r: u8,
    g: u8,
    b: u8,
}

#[repr(C)]
#[derive(Clone, Copy, Default)]
pub struct rio_go_cell {
    codepoint: u32,
    fg: rio_go_color,
    bg: rio_go_color,
    underline: rio_go_color,
    style: u16,
    width: u8,
    flags: u8,
}

#[repr(C)]
#[derive(Default)]
pub struct rio_go_frame {
    columns: u16,
    rows: u16,
    cursor_row: u16,
    cursor_col: u16,
    cursor_shape: u8,
    alt_screen: bool,
    has_selection: bool,
    selection_block: bool,
    selection_start_row: u16,
    selection_start_col: u16,
    selection_end_row: u16,
    selection_end_col: u16,
    display_offset: u64,
}

#[repr(C)]
pub struct rio_go_match {
    start_line: u64,
    start_col: u16,
    end_line: u64,
    end_col: u16,
}

#[repr(C)]
pub struct rio_go_event {
    kind: u32,
    text: rio_go_string,
    text2: rio_go_string,
    a: i32,
    b: u32,
    has_status: bool,
    duration_ns: u64,
}

impl rio_go_event {
    fn new(kind: u32) -> Self {
        Self {
            kind,
            text: rio_go_string::NONE,
            text2: rio_go_string::NONE,
            a: 0,
            b: 0,
            has_status: false,
            duration_ns: 0,
        }
    }
}

/// What the program asked of the host, kept in Rust until the Go side
/// takes it.
enum Event {
    Title(String, Option<String>),
    Bell,
    CursorBlink,
    Progress(u8, u8),
    CommandFinished(Option<i32>, std::time::Duration),
    Notification(String, String),
    Clipboard(ClipboardType, String),
    Closed,
}

#[derive(Default)]
struct Queue {
    output: VecDeque<u8>,
    events: Vec<Event>,
}

/// librio calls the delegate inside the surface calls, sometimes with
/// the terminal locked, so it only queues.
struct Delegate(Arc<Mutex<Queue>>);

impl Delegate {
    fn push(&self, event: Event) {
        lock(&self.0).events.push(event);
    }
}

impl SurfaceDelegate for Delegate {
    // The Go side takes snapshots when it wants to.
    fn wakeup(&self, _: SurfaceId) {}

    fn action(&self, _: SurfaceId, action: Action) {
        let event = match action {
            Action::SetTitle { title, subtitle } => Event::Title(title, subtitle),
            Action::RingBell => Event::Bell,
            Action::CursorBlinkingChange => Event::CursorBlink,
            Action::Progress { state, value } => Event::Progress(state, value),
            Action::CommandFinished {
                exit_status,
                duration,
            } => Event::CommandFinished(exit_status, duration),
            Action::DesktopNotification { title, body } => Event::Notification(title, body),
            _ => return,
        };
        self.push(event);
    }

    fn clipboard_write(&self, _: SurfaceId, kind: ClipboardType, text: String) {
        self.push(Event::Clipboard(kind, text));
    }

    fn close_surface(&self, _: SurfaceId) {
        self.push(Event::Closed);
    }

    fn output(&self, _: SurfaceId, bytes: &[u8]) {
        lock(&self.0).output.extend(bytes);
    }
}

/// A panic while the queue is locked leaves it as it was: keep using it.
fn lock(queue: &Mutex<Queue>) -> MutexGuard<'_, Queue> {
    queue.lock().unwrap_or_else(|e| e.into_inner())
}

/// One terminal. The state goes before the surface, and the surface
/// before the engine, as they drop in that order.
pub struct rio_go_terminal {
    state: RenderState,
    surface: Surface,
    _engine: Engine,
    queue: Arc<Mutex<Queue>>,
    /// The viewport size, to keep selection ends inside the grid: rio-vt
    /// indexes past it for an end below the last row. librio subtracts the
    /// display offset from the row, so the row also gets a floor far above
    /// any history, which rio-vt clamps, and the subtraction cannot wrap.
    columns: u16,
    rows: u16,
}

impl rio_go_terminal {
    fn clamp(&self, row: i32, col: u16) -> (i32, usize) {
        (
            row.clamp(i32::MIN / 2, i32::from(self.rows) - 1),
            usize::from(col.min(self.columns - 1)),
        )
    }
}

fn guard<T>(fallback: T, f: impl FnOnce() -> T) -> T {
    catch_unwind(AssertUnwindSafe(f)).unwrap_or(fallback)
}

unsafe fn bytes<'a>(ptr: *const u8, len: usize) -> &'a [u8] {
    if len == 0 {
        &[]
    } else {
        std::slice::from_raw_parts(ptr, len)
    }
}

unsafe fn text<'a>(ptr: *const c_char, len: usize) -> std::borrow::Cow<'a, str> {
    String::from_utf8_lossy(bytes(ptr as *const u8, len))
}

fn set_err(err: *mut rio_go_string, message: String) {
    if !err.is_null() {
        unsafe { *err = rio_go_string::new(message) };
    }
}

#[no_mangle]
pub extern "C" fn rio_go_abi_version() -> u32 {
    ABI_VERSION
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_new(
    columns: u16,
    rows: u16,
    pixel_width: u16,
    pixel_height: u16,
    scrollback: usize,
    err: *mut rio_go_string,
) -> *mut rio_go_terminal {
    let made = catch_unwind(|| {
        let queue = Arc::new(Mutex::new(Queue::default()));
        let engine = Engine::new(Arc::new(Delegate(queue.clone())));
        let surface = engine
            .create_surface(&SurfaceDesc {
                shell: None,
                args: Vec::new(),
                working_dir: None,
                cols: columns,
                rows,
                pixel_width,
                pixel_height,
                scrollback,
            })
            .map_err(|e| e.to_string())?;
        // The first update fills the state; its rows stay dirty for the
        // first snapshot.
        let mut state = RenderState::new(&surface);
        state.update();
        Ok::<_, String>(rio_go_terminal {
            state,
            surface,
            _engine: engine,
            queue,
            columns,
            rows,
        })
    });
    match made {
        Ok(Ok(t)) => Box::into_raw(Box::new(t)),
        Ok(Err(message)) => {
            set_err(err, message);
            std::ptr::null_mut()
        }
        Err(_) => {
            set_err(err, "panic in librio".to_string());
            std::ptr::null_mut()
        }
    }
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_free(t: *mut rio_go_terminal) {
    if !t.is_null() {
        guard((), || drop(Box::from_raw(t)));
    }
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_string_free(s: rio_go_string) {
    if s.len > 0 {
        drop(Box::from_raw(std::ptr::slice_from_raw_parts_mut(
            s.ptr as *mut u8,
            s.len,
        )));
    }
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_write(t: *mut rio_go_terminal, ptr: *const u8, len: usize) {
    let t = &*t;
    guard((), || t.surface.inject_output(bytes(ptr, len)));
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_resize(
    t: *mut rio_go_terminal,
    columns: u16,
    rows: u16,
    pixel_width: u16,
    pixel_height: u16,
) {
    let t = &mut *t;
    guard((), || {
        t.surface.resize(columns, rows, pixel_width, pixel_height);
        t.columns = columns;
        t.rows = rows;
    });
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_output_len(t: *const rio_go_terminal) -> usize {
    let t = &*t;
    guard(0, || lock(&t.queue).output.len())
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_read_output(
    t: *mut rio_go_terminal,
    buf: *mut u8,
    cap: usize,
) -> usize {
    let t = &*t;
    guard(0, || {
        let mut queue = lock(&t.queue);
        let n = queue.output.len().min(cap);
        if n == 0 {
            return 0;
        }
        let out = std::slice::from_raw_parts_mut(buf, n);
        for (dst, src) in out.iter_mut().zip(queue.output.drain(..n)) {
            *dst = src;
        }
        n
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_take_events(
    t: *mut rio_go_terminal,
    len: *mut usize,
) -> *mut rio_go_event {
    let t = &*t;
    *len = 0;
    guard(std::ptr::null_mut(), || {
        let events = std::mem::take(&mut lock(&t.queue).events);
        if events.is_empty() {
            return std::ptr::null_mut();
        }
        let out: Box<[rio_go_event]> = events.into_iter().map(c_event).collect();
        *len = out.len();
        Box::into_raw(out) as *mut rio_go_event
    })
}

fn c_event(event: Event) -> rio_go_event {
    match event {
        Event::Title(title, subtitle) => rio_go_event {
            text: rio_go_string::new(title),
            text2: rio_go_string::from_option(subtitle),
            ..rio_go_event::new(EVENT_TITLE)
        },
        Event::Bell => rio_go_event::new(EVENT_BELL),
        Event::CursorBlink => rio_go_event::new(EVENT_CURSOR_BLINK),
        Event::Progress(state, value) => rio_go_event {
            a: state.into(),
            b: value.into(),
            ..rio_go_event::new(EVENT_PROGRESS)
        },
        Event::CommandFinished(status, duration) => rio_go_event {
            a: status.unwrap_or(0),
            has_status: status.is_some(),
            duration_ns: duration.as_nanos().try_into().unwrap_or(u64::MAX),
            ..rio_go_event::new(EVENT_COMMAND_FINISHED)
        },
        Event::Notification(title, body) => rio_go_event {
            text: rio_go_string::new(title),
            text2: rio_go_string::new(body),
            ..rio_go_event::new(EVENT_NOTIFICATION)
        },
        Event::Clipboard(kind, text) => rio_go_event {
            text: rio_go_string::new(text),
            a: match kind {
                ClipboardType::Clipboard => 0,
                ClipboardType::Selection => 1,
            },
            ..rio_go_event::new(EVENT_CLIPBOARD)
        },
        Event::Closed => rio_go_event::new(EVENT_CLOSED),
    }
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_events_free(events: *mut rio_go_event, len: usize) {
    if events.is_null() {
        return;
    }
    let events = Box::from_raw(std::ptr::slice_from_raw_parts_mut(events, len));
    for event in events.iter() {
        rio_go_string_free(std::ptr::read(&event.text));
        rio_go_string_free(std::ptr::read(&event.text2));
    }
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_update(t: *mut rio_go_terminal, frame: *mut rio_go_frame) {
    let t = &mut *t;
    *frame = guard(rio_go_frame::default(), || {
        let state = &mut t.state;
        state.update();
        let (cursor_row, cursor_col) = state.cursor();
        let mut out = rio_go_frame {
            columns: state.columns() as u16,
            rows: state.lines() as u16,
            cursor_row: cursor_row as u16,
            cursor_col: cursor_col as u16,
            cursor_shape: if state.cursor_visible() {
                match state.cursor_shape() {
                    CursorShape::Block => CURSOR_BLOCK,
                    CursorShape::Underline => CURSOR_UNDERLINE,
                    CursorShape::Beam => CURSOR_BEAM,
                    CursorShape::Hidden => CURSOR_HIDDEN,
                }
            } else {
                CURSOR_HIDDEN
            },
            alt_screen: state.alt_screen(),
            display_offset: state.display_offset() as u64,
            ..Default::default()
        };
        if let Some(sel) = state.selection() {
            out.has_selection = true;
            out.selection_block = sel.is_block;
            out.selection_start_row = sel.start_line;
            out.selection_start_col = sel.start_col;
            out.selection_end_row = sel.end_line;
            out.selection_end_col = sel.end_col;
        }
        out
    });
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_row_cells(
    t: *const rio_go_terminal,
    row: u16,
    cells: *mut rio_go_cell,
    cap: usize,
) -> usize {
    let t = &*t;
    guard(0, || {
        let state = &t.state;
        let row = row as usize;
        if row >= state.lines() {
            return 0;
        }
        let n = state.columns().min(cap);
        let out = std::slice::from_raw_parts_mut(cells, n);
        let colors = state.term_colors();
        for (col, cell) in out.iter_mut().enumerate() {
            *cell = match state.square(row, col) {
                Some(square) => c_cell(state, colors, row, col, square),
                None => rio_go_cell::default(),
            };
        }
        n
    })
}

fn c_cell(
    state: &RenderState,
    colors: &TermColors,
    row: usize,
    col: usize,
    square: &Square,
) -> rio_go_cell {
    let style = state.style_at(row, col, square);
    let mut flags = 0;
    if square.wrapline() {
        flags |= CELL_FLAG_WRAPLINE;
    }
    if state.cluster_of(square).is_some() {
        flags |= CELL_FLAG_CLUSTER;
    }
    if state.link_at(row, col).is_some() {
        flags |= CELL_FLAG_HYPERLINK;
    }
    let underline = match style.underline_color {
        Some(color) => {
            flags |= CELL_FLAG_UNDERLINE_COLOR;
            resolve(color, colors)
        }
        None => rio_go_color {
            kind: COLOR_NONE,
            ..Default::default()
        },
    };
    let (codepoint, width) = if square.is_bg_only() {
        (' ', Wide::Narrow)
    } else {
        match square.c() {
            '\0' => (' ', square.wide()),
            c => (c, square.wide()),
        }
    };
    rio_go_cell {
        codepoint: codepoint as u32,
        fg: resolve(style.fg, colors),
        bg: resolve(style.bg, colors),
        underline,
        style: style.flags.bits(),
        width: width as u8,
        flags,
    }
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_row_dirty(t: *const rio_go_terminal, row: u16) -> bool {
    let t = &*t;
    guard(false, || t.state.row_dirty(row as usize))
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_reset_dirty(t: *mut rio_go_terminal) {
    let t = &mut *t;
    guard((), || t.state.reset_dirty());
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_cell_text(
    t: *const rio_go_terminal,
    row: u16,
    col: u16,
) -> rio_go_string {
    let t = &*t;
    guard(rio_go_string::NONE, || {
        rio_go_string::from_option(t.state.cell_cluster_text(row as usize, col as usize))
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_link_at(
    t: *const rio_go_terminal,
    row: u16,
    col: u16,
) -> rio_go_string {
    let t = &*t;
    guard(rio_go_string::NONE, || {
        rio_go_string::from_option(
            t.state
                .link_at(row as usize, col as usize)
                .map(str::to_string),
        )
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_send(t: *mut rio_go_terminal, ptr: *const c_char, len: usize) {
    let t = &*t;
    guard((), || {
        t.surface.write(bytes(ptr as *const u8, len).to_vec())
    });
}

#[no_mangle]
#[allow(clippy::too_many_arguments)]
pub unsafe extern "C" fn rio_go_key(
    t: *mut rio_go_terminal,
    action: u32,
    key: u32,
    codepoint: u32,
    function_key: u8,
    mods: u8,
    consumed_mods: u8,
    composing: bool,
    text_ptr: *const c_char,
    text_len: usize,
) -> bool {
    let t = &*t;
    guard(false, || {
        let key = match key {
            0 => char::from_u32(codepoint).map(Key::Char),
            1 => Some(Key::Enter),
            2 => Some(Key::Tab),
            3 => Some(Key::Backspace),
            4 => Some(Key::Escape),
            5 => Some(Key::Up),
            6 => Some(Key::Down),
            7 => Some(Key::Left),
            8 => Some(Key::Right),
            9 => Some(Key::Home),
            10 => Some(Key::End),
            11 => Some(Key::PageUp),
            12 => Some(Key::PageDown),
            13 => Some(Key::Insert),
            14 => Some(Key::Delete),
            15 => Some(Key::F(function_key)),
            17 => Some(Key::CapsLock),
            18 => Some(Key::ShiftLeft),
            19 => Some(Key::ShiftRight),
            20 => Some(Key::ControlLeft),
            21 => Some(Key::ControlRight),
            22 => Some(Key::AltLeft),
            23 => Some(Key::AltRight),
            24 => Some(Key::SuperLeft),
            25 => Some(Key::SuperRight),
            26 => char::from_u32(codepoint)
                .and_then(Keypad::from_symbol)
                .map(Key::Keypad),
            _ => None,
        };
        let text = text(text_ptr, text_len);
        t.surface.key(&KeyEvent {
            action: match action {
                1 => KeyAction::Repeat,
                2 => KeyAction::Release,
                _ => KeyAction::Press,
            },
            key,
            mods: Modifiers::from_bits_truncate(mods),
            consumed_mods: Modifiers::from_bits_truncate(consumed_mods),
            text: (!text.is_empty()).then(|| text.into_owned()),
            composing,
        })
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_paste(t: *mut rio_go_terminal, ptr: *const c_char, len: usize) {
    let t = &*t;
    guard((), || t.surface.paste(text(ptr, len).into_owned()));
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_paste_is_safe(
    t: *const rio_go_terminal,
    ptr: *const c_char,
    len: usize,
) -> bool {
    let t = &*t;
    guard(false, || t.surface.paste_is_safe(&text(ptr, len)))
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_set_focus(t: *mut rio_go_terminal, focused: bool) {
    let t = &*t;
    guard((), || t.surface.set_focus(focused));
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_mode_bits(t: *const rio_go_terminal) -> u32 {
    let t = &*t;
    guard(0, || t.surface.mode_bits())
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_scroll(t: *mut rio_go_terminal, lines: i32) {
    let t = &*t;
    // rio-vt adds lines to the display offset as an i32; keep that sum from
    // wrapping. History is far shorter, so the result is the same.
    let lines = lines.clamp(i32::MIN / 2, i32::MAX / 2);
    guard((), || t.surface.scroll(lines));
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_scroll_wheel(
    t: *mut rio_go_terminal,
    lines: i32,
    col: u16,
    row: u16,
    mods: u8,
) -> bool {
    let t = &*t;
    guard(false, || {
        t.surface
            .scroll_wheel(lines, col, row, Modifiers::from_bits_truncate(mods))
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_mouse_button(
    t: *mut rio_go_terminal,
    col: u16,
    row: u16,
    button: u8,
    pressed: bool,
    mods: u8,
) -> bool {
    let t = &*t;
    guard(false, || {
        t.surface.mouse_button(
            col,
            row,
            button,
            pressed,
            Modifiers::from_bits_truncate(mods),
        )
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_mouse_motion(
    t: *mut rio_go_terminal,
    col: u16,
    row: u16,
    button: u8,
    mods: u8,
) -> bool {
    let t = &*t;
    guard(false, || {
        t.surface
            .mouse_motion(col, row, button, Modifiers::from_bits_truncate(mods))
    })
}

fn side(right_half: bool) -> Side {
    if right_half {
        Side::Right
    } else {
        Side::Left
    }
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_selection_begin(
    t: *mut rio_go_terminal,
    row: i32,
    col: u16,
    kind: u8,
    right_half: bool,
) {
    let t = &*t;
    let kind = match kind {
        1 => SelectionKind::Word,
        2 => SelectionKind::Line,
        3 => SelectionKind::Block,
        _ => SelectionKind::Simple,
    };
    let (row, col) = t.clamp(row, col);
    guard((), || {
        t.surface.selection_begin(row, col, kind, side(right_half))
    });
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_selection_update(
    t: *mut rio_go_terminal,
    row: i32,
    col: u16,
    right_half: bool,
) {
    let t = &*t;
    let (row, col) = t.clamp(row, col);
    guard((), || {
        t.surface.selection_update(row, col, side(right_half))
    });
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_selection_clear(t: *mut rio_go_terminal) {
    let t = &*t;
    guard((), || t.surface.selection_clear());
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_selection_text(t: *const rio_go_terminal) -> rio_go_string {
    let t = &*t;
    guard(rio_go_string::NONE, || {
        rio_go_string::from_option(t.surface.selection_text())
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_history_size(t: *const rio_go_terminal) -> u64 {
    let t = &*t;
    guard(0, || t.surface.history_size() as u64)
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_dump(t: *const rio_go_terminal) -> rio_go_string {
    let t = &*t;
    guard(rio_go_string::NONE, || rio_go_string::new(t.surface.dump()))
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_serialize(t: *const rio_go_terminal) -> rio_go_string {
    let t = &*t;
    guard(rio_go_string::NONE, || {
        rio_go_string::new(t.surface.serialize())
    })
}

#[no_mangle]
pub unsafe extern "C" fn rio_go_search(
    t: *const rio_go_terminal,
    pattern: *const c_char,
    pattern_len: usize,
    max: usize,
    out: *mut rio_go_match,
    cap: usize,
    err: *mut rio_go_string,
) -> i64 {
    let t = &*t;
    let result = catch_unwind(AssertUnwindSafe(|| {
        let pattern = std::str::from_utf8(bytes(pattern as *const u8, pattern_len))
            .map_err(|_| "pattern is not valid UTF-8".to_string())?;
        if let Err(e) = RegexSearch::new(pattern) {
            let mut message = e.to_string();
            let mut source = std::error::Error::source(&*e);
            while let Some(cause) = source {
                message = format!("{message}: {cause}");
                source = cause.source();
            }
            return Err(message);
        }
        // librio's search returns one match for a max of 0.
        if max == 0 {
            return Ok(0);
        }
        let matches = t
            .surface
            .search(pattern, max)
            .ok_or_else(|| "invalid pattern".to_string())?;
        for (i, &(start_line, start_col, end_line, end_col)) in matches.iter().take(cap).enumerate()
        {
            *out.add(i) = rio_go_match {
                start_line: start_line.into(),
                start_col,
                end_line: end_line.into(),
                end_col,
            };
        }
        Ok(matches.len() as i64)
    }));
    match result {
        Ok(Ok(found)) => found,
        Ok(Err(message)) => {
            set_err(err, message);
            -1
        }
        Err(_) => {
            set_err(err, "panic in librio".to_string());
            -1
        }
    }
}

/// Rio's default palette, for colors the program did not set.
fn theme() -> &'static Colors {
    static THEME: OnceLock<Colors> = OnceLock::new();
    THEME.get_or_init(Colors::default)
}

/// A color as the program chose it, with its RGB: from the program's
/// own palette changes (OSC 4, 10, 11) when it made one, else from Rio's
/// default theme.
fn resolve(color: AnsiColor, colors: &TermColors) -> rio_go_color {
    let (kind, value, index) = match color {
        AnsiColor::Named(named) => (COLOR_NAMED, named as u16, named as usize),
        AnsiColor::Indexed(index) => (COLOR_INDEXED, index as u16, index as usize),
        AnsiColor::Spec(rgb) => {
            return rio_go_color {
                kind: COLOR_RGB,
                value: 0,
                r: rgb.r,
                g: rgb.g,
                b: rgb.b,
            }
        }
    };
    let (r, g, b) = match colors[index] {
        Some(arr) => {
            let rgb = ColorRgb::from_color_arr(arr);
            (rgb.r, rgb.g, rgb.b)
        }
        None => match color {
            AnsiColor::Named(named) => named_rgb(theme(), named),
            AnsiColor::Indexed(index) => indexed_rgb(theme(), index),
            AnsiColor::Spec(_) => unreachable!(),
        },
    };
    rio_go_color {
        kind,
        value,
        r,
        g,
        b,
    }
}

// The palette code below is from librio's C API (librio/src/capi.rs),
// which a build without the pty feature leaves out.

fn arr_rgb(c: [f32; 4]) -> (u8, u8, u8) {
    (
        (c[0].clamp(0.0, 1.0) * 255.0).round() as u8,
        (c[1].clamp(0.0, 1.0) * 255.0).round() as u8,
        (c[2].clamp(0.0, 1.0) * 255.0).round() as u8,
    )
}

fn ansi16(t: &Colors, i: u8) -> (u8, u8, u8) {
    let arr = match i & 0x0f {
        0 => t.black,
        1 => t.red,
        2 => t.green,
        3 => t.yellow,
        4 => t.blue,
        5 => t.magenta,
        6 => t.cyan,
        7 => t.white,
        8 => t.light_black,
        9 => t.light_red,
        10 => t.light_green,
        11 => t.light_yellow,
        12 => t.light_blue,
        13 => t.light_magenta,
        14 => t.light_cyan,
        _ => t.light_white,
    };
    arr_rgb(arr)
}

fn indexed_rgb(t: &Colors, i: u8) -> (u8, u8, u8) {
    match i {
        0..=15 => ansi16(t, i),
        16..=231 => {
            const STEPS: [u8; 6] = [0, 95, 135, 175, 215, 255];
            let i = i - 16;
            (
                STEPS[(i / 36) as usize],
                STEPS[((i / 6) % 6) as usize],
                STEPS[(i % 6) as usize],
            )
        }
        _ => {
            let v = 8 + (i - 232) * 10;
            (v, v, v)
        }
    }
}

fn dim((r, g, b): (u8, u8, u8)) -> (u8, u8, u8) {
    (
        (u16::from(r) * 2 / 3) as u8,
        (u16::from(g) * 2 / 3) as u8,
        (u16::from(b) * 2 / 3) as u8,
    )
}

fn named_rgb(t: &Colors, n: NamedColor) -> (u8, u8, u8) {
    use NamedColor::*;
    let dim_or = |explicit: Option<[f32; 4]>, base: u8| {
        explicit
            .map(arr_rgb)
            .unwrap_or_else(|| dim(ansi16(t, base)))
    };
    match n {
        Black => ansi16(t, 0),
        Red => ansi16(t, 1),
        Green => ansi16(t, 2),
        Yellow => ansi16(t, 3),
        Blue => ansi16(t, 4),
        Magenta => ansi16(t, 5),
        Cyan => ansi16(t, 6),
        White => ansi16(t, 7),
        LightBlack => ansi16(t, 8),
        LightRed => ansi16(t, 9),
        LightGreen => ansi16(t, 10),
        LightYellow => ansi16(t, 11),
        LightBlue => ansi16(t, 12),
        LightMagenta => ansi16(t, 13),
        LightCyan => ansi16(t, 14),
        LightWhite => ansi16(t, 15),
        Foreground => arr_rgb(t.foreground),
        LightForeground => arr_rgb(t.light_foreground.unwrap_or(t.foreground)),
        DimForeground => t
            .dim_foreground
            .map(arr_rgb)
            .unwrap_or_else(|| dim(arr_rgb(t.foreground))),
        Background => arr_rgb(t.background.0),
        Cursor => arr_rgb(t.cursor),
        DimBlack => dim_or(t.dim_black, 0),
        DimRed => dim_or(t.dim_red, 1),
        DimGreen => dim_or(t.dim_green, 2),
        DimYellow => dim_or(t.dim_yellow, 3),
        DimBlue => dim_or(t.dim_blue, 4),
        DimMagenta => dim_or(t.dim_magenta, 5),
        DimCyan => dim_or(t.dim_cyan, 6),
        DimWhite => dim_or(t.dim_white, 7),
    }
}
