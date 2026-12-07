//! librio as a WASI reactor for librio-go, and as a native static library
//! with the same functions behind one C entry point (see `native`).
//!
//! `librio-wasm` speaks wasm-bindgen, which only JavaScript can host. This
//! is the same `librio` (no `pty` feature) behind a flat ABI any WebAssembly
//! runtime can call. It targets wasm32-wasip1 so the clock (synchronized
//! updates, image stamps, command durations) and hash seeds come from WASI.
//!
//! One module instance is one terminal, so instances share nothing.
//!
//! Conventions:
//! - Bytes go in through a scratch buffer: the host calls `rio_buffer(len)`,
//!   writes at the returned address, then passes `len` to the call.
//! - Bytes come out as a packed `ptr << 32 | len`, valid until the next call.
//!   0 means "none"; a present but empty result has a nonzero ptr.
//! - Integers in results are little-endian u32 words.
//! - Events are queued while librio holds the terminal lock and collected
//!   with `rio_events`.
//! - A panic traps, or natively unwinds to `rio_call`, hence "C-unwind". The
//!   host must then discard the terminal.

#[cfg(not(target_arch = "wasm32"))]
mod native;

use std::cell::RefCell;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};

use librio::{
    Action, AnsiColor, BlockedKind, ClipboardType, ColorRgb, CursorShape, Engine, ImageLayer,
    ImageProtocol, Key, KeyAction, KeyEvent, Modifiers, ProgramState, ProgramStatusEvent,
    RenderState, SelectionKind, Side, Surface, SurfaceDelegate, SurfaceDesc, SurfaceId,
};

/// Scratch capacity kept between calls; one-off larger inputs are released.
#[cfg(target_arch = "wasm32")]
const SCRATCH_KEEP: usize = 64 * 1024;
/// Palette slots in a frame: 256 indexed colors, then the named ones.
const COLORS: usize = 269;
/// "No value" for optional words.
const NONE: u32 = u32::MAX;

const EVENT_OUTPUT: u32 = 0;
const EVENT_WAKEUP: u32 = 1;
const EVENT_TITLE: u32 = 2;
const EVENT_BELL: u32 = 3;
const EVENT_CURSOR_BLINK: u32 = 4;
const EVENT_PROGRESS: u32 = 5;
const EVENT_CLIPBOARD: u32 = 6;
const EVENT_COMMAND_FINISHED: u32 = 7;
const EVENT_NOTIFICATION: u32 = 8;
const EVENT_PROGRAM_STATUS: u32 = 9;

const CELL_HAS_EXTRAS: u32 = 1 << 23;

#[derive(Default)]
struct Writer(Vec<u8>);

impl Writer {
    fn word(&mut self, value: u32) {
        self.0.extend_from_slice(&value.to_le_bytes());
    }

    fn long(&mut self, value: u64) {
        self.0.extend_from_slice(&value.to_le_bytes());
    }

    /// A length word, then the bytes.
    fn bytes(&mut self, bytes: &[u8]) {
        self.word(bytes.len() as u32);
        self.0.extend_from_slice(bytes);
    }

    /// Like `bytes`, with `NONE` as the length of an absent string.
    fn opt(&mut self, text: Option<&str>) {
        match text {
            Some(text) => self.bytes(text.as_bytes()),
            None => self.word(NONE),
        }
    }
}

#[derive(Default)]
struct Delegate {
    events: Mutex<Writer>,
    /// Coalesces wakeups: one per collection is all a host can use.
    woken: AtomicBool,
    program_status: bool,
}

impl SurfaceDelegate for Delegate {
    fn wakeup(&self, _: SurfaceId) {
        if !self.woken.swap(true, Ordering::Relaxed) {
            self.events.lock().unwrap().word(EVENT_WAKEUP);
        }
    }

    fn action(&self, _: SurfaceId, action: Action) {
        let mut out = self.events.lock().unwrap();
        match action {
            Action::SetTitle { title, subtitle } => {
                out.word(EVENT_TITLE);
                out.bytes(title.as_bytes());
                out.opt(subtitle.as_deref());
            }
            Action::RingBell => out.word(EVENT_BELL),
            Action::CursorBlinkingChange => out.word(EVENT_CURSOR_BLINK),
            Action::Progress { state, value } => {
                out.word(EVENT_PROGRESS);
                out.word(state.into());
                out.word(value.into());
            }
            Action::CommandFinished {
                exit_status,
                duration,
            } => {
                out.word(EVENT_COMMAND_FINISHED);
                out.word(exit_status.is_some().into());
                out.word(exit_status.unwrap_or(0) as u32);
                out.long(duration.as_nanos() as u64);
            }
            Action::DesktopNotification { title, body } => {
                out.word(EVENT_NOTIFICATION);
                out.bytes(title.as_bytes());
                out.bytes(body.as_bytes());
            }
            Action::ProgramStatus(event) => {
                out.word(EVENT_PROGRAM_STATUS);
                match event {
                    ProgramStatusEvent::Report(status) => {
                        out.word(0);
                        out.word(match status.state {
                            ProgramState::Idle => 0,
                            ProgramState::Working => 1,
                            ProgramState::Done => 2,
                            ProgramState::Blocked => 3,
                            ProgramState::Error => 4,
                            ProgramState::Clear => 5,
                        });
                        out.word(match status.kind {
                            None => 0,
                            Some(BlockedKind::Permission) => 1,
                            Some(BlockedKind::Question) => 2,
                            Some(BlockedKind::Auth) => 3,
                        });
                        out.word(status.progress.map_or(NONE, u32::from));
                        for text in [&status.id, &status.app, &status.msg, &status.title] {
                            out.opt(text.as_deref());
                        }
                    }
                    ProgramStatusEvent::PromptStart => out.word(1),
                    ProgramStatusEvent::Reset => out.word(2),
                }
            }
            // `Action` is non_exhaustive.
            _ => {}
        }
    }

    fn clipboard_write(&self, _: SurfaceId, kind: ClipboardType, text: String) {
        let mut out = self.events.lock().unwrap();
        out.word(EVENT_CLIPBOARD);
        out.word(match kind {
            ClipboardType::Clipboard => 0,
            ClipboardType::Selection => 1,
        });
        out.bytes(text.as_bytes());
    }

    fn handles_program_status(&self) -> bool {
        self.program_status
    }

    fn output(&self, _: SurfaceId, bytes: &[u8]) {
        let mut out = self.events.lock().unwrap();
        out.word(EVENT_OUTPUT);
        out.bytes(bytes);
    }
}

struct Terminal {
    surface: Surface,
    state: RenderState,
    delegate: Arc<Delegate>,
    cols: u16,
    rows: u16,
    /// Size of the last frame handed out; a different one resends every row.
    frame_size: (usize, usize),
}

thread_local! {
    static TERMINAL: RefCell<Option<Box<Terminal>>> = const { RefCell::new(None) };
    #[cfg(target_arch = "wasm32")]
    static INPUT: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
    static RESULT: RefCell<Vec<u8>> = const { RefCell::new(Vec::new()) };
}

fn with<R>(f: impl FnOnce(&mut Terminal) -> R) -> R {
    TERMINAL.with_borrow_mut(|term| f(term.as_mut().expect("rio_new was not called")))
}

#[cfg(not(target_arch = "wasm32"))]
use native::with_input;

#[cfg(target_arch = "wasm32")]
fn with_input<R>(len: u32, f: impl FnOnce(&[u8]) -> R) -> R {
    INPUT.with_borrow_mut(|input| {
        let result = f(&input[..len as usize]);
        if input.len() > SCRATCH_KEEP {
            input.truncate(SCRATCH_KEEP);
            input.shrink_to_fit();
        }
        result
    })
}

fn with_text<R>(len: u32, f: impl FnOnce(&str) -> R) -> R {
    with_input(len, |bytes| f(&String::from_utf8_lossy(bytes)))
}

fn ret(bytes: Vec<u8>) -> u64 {
    RESULT.with_borrow_mut(|result| {
        *result = bytes;
        // An empty Vec's dangling pointer is nonzero, as the ABI wants.
        #[cfg(target_arch = "wasm32")]
        return ((result.as_ptr() as u64) << 32) | result.len() as u64;
        // Too small for a native pointer: `rio_call` passes it separately.
        #[cfg(not(target_arch = "wasm32"))]
        1
    })
}

fn ret_text(text: Option<String>) -> u64 {
    text.map_or(0, |text| ret(text.into_bytes()))
}

fn mods(bits: u32) -> Modifiers {
    Modifiers::from_bits_truncate(bits as u8)
}

fn side(right: u32) -> Side {
    if right != 0 {
        Side::Right
    } else {
        Side::Left
    }
}

/// `kind << 24 | payload`: named (the `NamedColor` discriminant), indexed, or
/// rgb. The host resolves named and indexed colors against its theme.
fn pack_color(color: AnsiColor) -> u32 {
    match color {
        AnsiColor::Named(named) => named as u32,
        AnsiColor::Indexed(index) => (1 << 24) | u32::from(index),
        AnsiColor::Spec(rgb) => (2 << 24) | pack_rgb(rgb),
    }
}

fn pack_rgb(rgb: ColorRgb) -> u32 {
    (u32::from(rgb.r) << 16) | (u32::from(rgb.g) << 8) | u32::from(rgb.b)
}

/// An input buffer of at least `len` bytes for the next call.
#[cfg(target_arch = "wasm32")]
#[no_mangle]
pub extern "C-unwind" fn rio_buffer(len: u32) -> *mut u8 {
    INPUT.with_borrow_mut(|input| {
        if input.len() < len as usize {
            input.resize(len as usize, 0);
        }
        input.as_mut_ptr()
    })
}

/// Create this instance's terminal. Returns 0, or an error message.
#[no_mangle]
pub extern "C-unwind" fn rio_new(
    cols: u32,
    rows: u32,
    pixel_width: u32,
    pixel_height: u32,
    scrollback: u32,
    program_status: u32,
) -> u64 {
    let delegate = Arc::new(Delegate {
        program_status: program_status != 0,
        ..Delegate::default()
    });
    let (cols, rows) = (cols as u16, rows as u16);
    let desc = SurfaceDesc {
        cols,
        rows,
        pixel_width: pixel_width as u16,
        pixel_height: pixel_height as u16,
        scrollback: scrollback as usize,
        ..SurfaceDesc::default()
    };
    let surface = match Engine::new(delegate.clone()).create_surface(&desc) {
        Ok(surface) => surface,
        Err(err) => return ret(err.to_string().into_bytes()),
    };
    // The host reads the cursor from the frame; moving it changes no row.
    surface.set_cursor_shaping_break(false);
    let mut state = RenderState::new(&surface);
    // Pull once now: an update is skipped during a synchronized update, so
    // a first frame taken inside one would otherwise have no rows.
    state.update();
    TERMINAL.set(Some(Box::new(Terminal {
        surface,
        state,
        delegate,
        cols,
        rows,
        frame_size: (0, 0),
    })));
    0
}

/// Events since the last call, 0 when there are none.
#[no_mangle]
pub extern "C-unwind" fn rio_events() -> u64 {
    with(|term| {
        term.delegate.woken.store(false, Ordering::Relaxed);
        let events = std::mem::take(&mut *term.delegate.events.lock().unwrap()).0;
        if events.is_empty() {
            return 0;
        }
        ret(events)
    })
}

// Input

#[no_mangle]
pub extern "C-unwind" fn rio_feed(len: u32) {
    with_input(len, |bytes| with(|term| term.surface.inject_output(bytes)))
}

#[no_mangle]
pub extern "C-unwind" fn rio_text(len: u32) {
    with_input(len, |bytes| with(|term| term.surface.write(bytes.to_vec())))
}

#[no_mangle]
pub extern "C-unwind" fn rio_paste(len: u32) {
    with_text(len, |text| with(|term| term.surface.paste(text)))
}

#[no_mangle]
pub extern "C-unwind" fn rio_paste_is_safe(len: u32) -> u32 {
    with_text(len, |text| with(|term| term.surface.paste_is_safe(text))).into()
}

#[no_mangle]
pub extern "C-unwind" fn rio_key(
    action: u32,
    tag: u32,
    codepoint: u32,
    modifiers: u32,
    consumed: u32,
    composing: u32,
    text_len: u32,
) -> u32 {
    // The tags are librio's C ABI (`RIO_KEY_*`).
    let symbol = char::from_u32(codepoint);
    let key = match tag {
        0 => match symbol {
            Some(c) => Some(Key::Char(c)),
            None => return 0,
        },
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
        // The codepoint carries the function key number.
        15 => Some(Key::F(codepoint as u8)),
        16 => None,
        17 => Some(Key::CapsLock),
        18 => Some(Key::ShiftLeft),
        19 => Some(Key::ShiftRight),
        20 => Some(Key::ControlLeft),
        21 => Some(Key::ControlRight),
        22 => Some(Key::AltLeft),
        23 => Some(Key::AltRight),
        24 => Some(Key::SuperLeft),
        25 => Some(Key::SuperRight),
        26 => match symbol.and_then(librio::key::Keypad::from_symbol) {
            Some(keypad) => Some(Key::Keypad(keypad)),
            None => return 0,
        },
        _ => return 0,
    };
    let event = KeyEvent {
        action: match action {
            1 => KeyAction::Repeat,
            2 => KeyAction::Release,
            _ => KeyAction::Press,
        },
        key,
        mods: mods(modifiers),
        consumed_mods: mods(consumed),
        text: (text_len > 0).then(|| with_text(text_len, str::to_owned)),
        composing: composing != 0,
    };
    with(|term| term.surface.key(&event)).into()
}

#[no_mangle]
pub extern "C-unwind" fn rio_mouse_button(
    row: u32,
    col: u32,
    button: u32,
    pressed: u32,
    modifiers: u32,
) -> u32 {
    with(|term| {
        term.surface.mouse_button(
            col as u16,
            row as u16,
            button as u8,
            pressed != 0,
            mods(modifiers),
        )
    })
    .into()
}

#[no_mangle]
pub extern "C-unwind" fn rio_mouse_motion(row: u32, col: u32, button: u32, modifiers: u32) -> u32 {
    with(|term| {
        term.surface
            .mouse_motion(col as u16, row as u16, button as u8, mods(modifiers))
    })
    .into()
}

#[no_mangle]
pub extern "C-unwind" fn rio_scroll_wheel(lines: i32, row: u32, col: u32, modifiers: u32) -> u32 {
    with(|term| {
        term.surface
            .scroll_wheel(lines, col as u16, row as u16, mods(modifiers))
    })
    .into()
}

#[no_mangle]
pub extern "C-unwind" fn rio_scroll(lines: i32) {
    with(|term| term.surface.scroll(lines))
}

#[no_mangle]
pub extern "C-unwind" fn rio_set_focus(focused: u32) {
    with(|term| term.surface.set_focus(focused != 0))
}

#[no_mangle]
pub extern "C-unwind" fn rio_set_alt_is_meta(enabled: u32) {
    with(|term| term.surface.set_alt_is_meta(enabled != 0))
}

#[no_mangle]
pub extern "C-unwind" fn rio_set_grapheme_clustering(enabled: u32) {
    with(|term| term.surface.set_grapheme_clustering(enabled != 0))
}

#[no_mangle]
pub extern "C-unwind" fn rio_resize(cols: u32, rows: u32, pixel_width: u32, pixel_height: u32) {
    with(|term| {
        (term.cols, term.rows) = (cols as u16, rows as u16);
        term.surface.resize(
            term.cols,
            term.rows,
            pixel_width as u16,
            pixel_height as u16,
        );
    })
}

#[no_mangle]
pub extern "C-unwind" fn rio_mode_bits() -> u32 {
    with(|term| term.surface.mode_bits())
}

// Selection. Positions outside the viewport are clamped to it, so a drag that
// leaves the window can't index past the grid.

impl Terminal {
    fn clamp(&self, row: i32, col: i32) -> (i32, usize) {
        (
            row.clamp(0, i32::from(self.rows) - 1),
            col.clamp(0, i32::from(self.cols) - 1) as usize,
        )
    }

    fn contains(&self, row: u32, col: u32) -> bool {
        row < u32::from(self.rows) && col < u32::from(self.cols)
    }
}

#[no_mangle]
pub extern "C-unwind" fn rio_selection_begin(row: i32, col: i32, kind: u32, right: u32) {
    let kind = match kind {
        1 => SelectionKind::Word,
        2 => SelectionKind::Line,
        3 => SelectionKind::Block,
        _ => SelectionKind::Simple,
    };
    with(|term| {
        let (row, col) = term.clamp(row, col);
        term.surface.selection_begin(row, col, kind, side(right));
    })
}

#[no_mangle]
pub extern "C-unwind" fn rio_selection_update(row: i32, col: i32, right: u32) {
    with(|term| {
        let (row, col) = term.clamp(row, col);
        term.surface.selection_update(row, col, side(right));
    })
}

#[no_mangle]
pub extern "C-unwind" fn rio_selection_clear() {
    with(|term| term.surface.selection_clear())
}

#[no_mangle]
pub extern "C-unwind" fn rio_selection_text() -> u64 {
    ret_text(with(|term| term.surface.selection_text()))
}

// Buffer

#[no_mangle]
pub extern "C-unwind" fn rio_dump() -> u64 {
    ret(with(|term| term.surface.dump()).into_bytes())
}

#[no_mangle]
pub extern "C-unwind" fn rio_serialize() -> u64 {
    ret(with(|term| term.surface.serialize()).into_bytes())
}

#[no_mangle]
pub extern "C-unwind" fn rio_working_dir() -> u64 {
    ret_text(with(|term| term.surface.working_dir()))
}

/// Matches as `[start_row, start_col, end_row, end_col]` words, rows counted
/// from the top of the scrollback; 0 for an invalid pattern.
#[no_mangle]
pub extern "C-unwind" fn rio_search(len: u32, max: u32) -> u64 {
    let matches = with_text(len, |pattern| {
        with(|term| term.surface.search(pattern, max as usize))
    });
    let Some(matches) = matches else { return 0 };
    let mut out = Writer::default();
    for (start_row, start_col, end_row, end_col) in matches {
        out.word(start_row);
        out.word(start_col.into());
        out.word(end_row);
        out.word(end_col.into());
    }
    ret(out.0)
}

/// The plain-text URL under a cell: `[start_col, end_col]`, then the URL.
#[no_mangle]
pub extern "C-unwind" fn rio_url_at(row: u32, col: u32) -> u64 {
    let url = with(|term| {
        term.contains(row, col)
            .then(|| term.surface.url_at(row as u16, col as u16))
            .flatten()
    });
    let Some((uri, start, end)) = url else {
        return 0;
    };
    let mut out = Writer::default();
    out.word(start.into());
    out.word(end.into());
    out.bytes(uri.as_bytes());
    ret(out.0)
}

// Frames

/// Pull a snapshot and return it with the rows that changed since the last
/// one: a header, the palette overrides, then each changed row as its index,
/// its cells (5 words each) and its extras (cluster text and hyperlinks).
#[no_mangle]
pub extern "C-unwind" fn rio_frame() -> u64 {
    with(|term| {
        term.state.update();
        let state = &term.state;
        let (lines, cols) = (state.lines(), state.columns());
        let resized = std::mem::replace(&mut term.frame_size, (lines, cols)) != (lines, cols);

        let mut out = Writer(Vec::with_capacity(4096));
        let (cursor_row, cursor_col) = state.cursor();
        for word in [
            lines,
            cols,
            cursor_row,
            cursor_col,
            match state.cursor_shape() {
                CursorShape::Block => 0,
                CursorShape::Underline => 1,
                CursorShape::Beam => 2,
                CursorShape::Hidden => 3,
            },
            state.display_offset(),
            term.surface.history_size(),
            state.alt_screen().into(),
        ] {
            out.word(word as u32);
        }
        match state.selection() {
            Some(sel) => {
                for word in [
                    1,
                    sel.start_line,
                    sel.start_col,
                    sel.end_line,
                    sel.end_col,
                    sel.is_block.into(),
                ] {
                    out.word(word.into());
                }
            }
            None => (0..6).for_each(|_| out.word(0)),
        }
        for index in 0..COLORS {
            out.word(match state.term_colors()[index] {
                Some(color) => pack_rgb(ColorRgb::from_color_arr(color)),
                None => NONE,
            });
        }

        let dirty: Vec<usize> = (0..lines)
            .filter(|&line| resized || state.row_dirty(line))
            .collect();
        out.word(dirty.len() as u32);
        for line in dirty {
            write_row(state, line, cols, &mut out);
        }
        term.state.reset_dirty();
        ret(out.0)
    })
}

/// The text of the view: no trailing blanks or blank rows. It pulls a snapshot
/// like `rio_frame`, but leaves the rows marked as changed for that.
#[no_mangle]
pub extern "C-unwind" fn rio_screen_text() -> u64 {
    with(|term| {
        term.state.update();
        let state = &term.state;
        let mut out = String::with_capacity(state.lines() * (state.columns() + 1));
        for line in 0..state.lines() {
            if line > 0 {
                out.push('\n');
            }
            let start = out.len();
            for col in 0..state.columns() {
                let square = state.square(line, col).expect("cell inside the frame");
                // 0 narrow, 1 wide, then the spacers (librio keeps the enum private).
                if square.wide() as u8 >= 2 {
                    continue;
                }
                match square.c() {
                    _ if square.is_bg_only() => out.push(' '),
                    '\0' => out.push(' '),
                    c => out.push(c),
                }
                if let Some(cluster) = state.cluster_of(square) {
                    out.extend(cluster);
                }
            }
            let text = out[start..].trim_end_matches(' ').len();
            out.truncate(start + text);
        }
        out.truncate(out.trim_end_matches('\n').len());
        ret(out.into_bytes())
    })
}

fn write_row(state: &RenderState, line: usize, cols: usize, out: &mut Writer) {
    out.word(line as u32);
    let mut extras = Writer::default();
    let mut count = 0;
    for col in 0..cols {
        let square = state.square(line, col).expect("cell inside the frame");
        let style = state.style_at(line, col, square);
        let cluster = state.cell_cluster_text(line, col);
        let link = state.link_at(line, col);
        let mut head = if square.is_bg_only() {
            0
        } else {
            square.c() as u32 & 0x1F_FFFF
        };
        head |= (square.wide() as u32) << 21;
        if cluster.is_some() || link.is_some() {
            head |= CELL_HAS_EXTRAS;
            count += 1;
            extras.word(col as u32);
            extras.opt(cluster.as_deref());
            extras.opt(link);
        }
        out.word(head);
        out.word(pack_color(style.fg));
        out.word(pack_color(style.bg));
        out.word(style.underline_color.map_or(NONE, pack_color));
        out.word(style.flags.bits().into());
    }
    out.word(count);
    out.0.extend_from_slice(&extras.0);
}

// Images, as of the last `rio_frame`.

/// Placements in view, in draw order: protocol, layer, id, stamp, z, then
/// x, y, width, height and the source rectangle as f32 bits.
#[no_mangle]
pub extern "C-unwind" fn rio_images(cell_width: f32, cell_height: f32) -> u64 {
    with(|term| {
        let mut out = Writer::default();
        for index in 0..term.state.image_count() {
            let Some(image) = term.state.image_placement(index, cell_width, cell_height) else {
                continue;
            };
            out.word(match image.protocol {
                ImageProtocol::Kitty => 0,
                ImageProtocol::Inline => 1,
            });
            out.word(match image.layer {
                ImageLayer::BelowBackground => 0,
                ImageLayer::BelowText => 1,
                ImageLayer::AboveText => 2,
            });
            out.long(image.image_id);
            out.long(image.image_stamp);
            out.word(image.z_index as u32);
            let geometry = image.geometry;
            for value in [geometry.x, geometry.y, geometry.width, geometry.height]
                .into_iter()
                .chain(geometry.source_rect)
            {
                out.word(value.to_bits());
            }
        }
        ret(out.0)
    })
}

/// An image as `[width, height]` words, then RGBA8 pixels; 0 when unknown.
#[no_mangle]
pub extern "C-unwind" fn rio_image_rgba(protocol: u32, id: u64) -> u64 {
    let protocol = match protocol {
        0 => ImageProtocol::Kitty,
        1 => ImageProtocol::Inline,
        _ => return 0,
    };
    with(|term| {
        let Some((width, height, _)) = term.state.image_info(protocol, id) else {
            return 0;
        };
        let mut out = Writer::default();
        out.word(width as u32);
        out.word(height as u32);
        let size = width * height * 4;
        out.0.resize(8 + size, 0);
        if term.state.image_rgba(protocol, id, &mut out.0[8..]) != size {
            return 0;
        }
        ret(out.0)
    })
}
