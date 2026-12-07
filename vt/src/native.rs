//! The native C ABI: an opaque handle and one entry point, `rio_call`, so that
//! a call from Go is one cgo crossing whatever it does.
//!
//! The functions in the crate root work on a thread's current terminal. Here
//! `rio_call` makes a handle's terminal current for one call, as goroutines
//! move between threads. The host must not use one handle concurrently.

use std::cell::Cell;
use std::panic::{catch_unwind, AssertUnwindSafe};

use crate::{Terminal, RESULT, TERMINAL};

#[derive(Default)]
pub struct Handle {
    terminal: Option<Box<Terminal>>,
    result: Vec<u8>,
}

/// What a call returned. `data` is valid until the handle's next call.
#[repr(C)]
pub struct Reply {
    value: u64,
    data: *const u8,
    len: usize,
    /// The call panicked: `data` is the message, and the handle may only be
    /// freed.
    panicked: u32,
}

thread_local! {
    static INPUT: Cell<(*const u8, usize)> = const { Cell::new((std::ptr::null(), 0)) };
}

pub fn with_input<R>(len: u32, f: impl FnOnce(&[u8]) -> R) -> R {
    let (data, available) = INPUT.get();
    assert!(
        len as usize <= available,
        "input is shorter than its length"
    );
    if len == 0 {
        return f(&[]);
    }
    // SAFETY: `rio_call`'s caller passed this many bytes, live for the call.
    f(unsafe { std::slice::from_raw_parts(data, len as usize) })
}

#[no_mangle]
pub extern "C" fn rio_handle_new() -> *mut Handle {
    // As terminals are moved between threads.
    fn assert_send<T: Send>() {}
    assert_send::<Handle>();
    Box::into_raw(Box::default())
}

/// # Safety
/// `handle` must come from `rio_handle_new` and not be used again.
#[no_mangle]
pub unsafe extern "C" fn rio_handle_free(handle: *mut Handle) {
    let handle = Box::from_raw(handle);
    let _ = catch_unwind(AssertUnwindSafe(|| drop(handle)));
}

/// # Safety
/// `handle` must be live and not in use by another call, `args` must point at
/// 8 words, and `input` at `input_len` bytes.
#[no_mangle]
pub unsafe extern "C" fn rio_call(
    handle: *mut Handle,
    op: u32,
    args: *const u64,
    input: *const u8,
    input_len: usize,
    reply: *mut Reply,
) {
    let handle = &mut *handle;
    let args = &*args.cast::<[u64; 8]>();
    INPUT.set((input, input_len));
    TERMINAL.set(handle.terminal.take());
    RESULT.set(std::mem::take(&mut handle.result));
    let outcome = catch_unwind(AssertUnwindSafe(|| dispatch(op, args)));
    handle.terminal = TERMINAL.take();
    handle.result = RESULT.take();
    INPUT.set((std::ptr::null(), 0));

    let panicked = outcome.is_err();
    let value = outcome.unwrap_or_else(|panic| {
        let message = panic
            .downcast_ref::<String>()
            .map(String::as_str)
            .or_else(|| panic.downcast_ref::<&str>().copied())
            .unwrap_or("unknown panic");
        handle.result = format!("panicked at op {op}: {message}").into_bytes();
        0
    });
    *reply = Reply {
        value,
        data: handle.result.as_ptr(),
        len: handle.result.len(),
        panicked: panicked.into(),
    };
}

/// The numbers are the `op` constants in engine.go.
fn dispatch(op: u32, args: &[u64; 8]) -> u64 {
    match op {
        0 => crate::rio_new(
            args[0] as u32,
            args[1] as u32,
            args[2] as u32,
            args[3] as u32,
            args[4] as u32,
            args[5] as u32,
        ),
        1 => crate::rio_events(),
        2 => {
            crate::rio_feed(args[0] as u32);
            0
        }
        3 => {
            crate::rio_text(args[0] as u32);
            0
        }
        4 => {
            crate::rio_paste(args[0] as u32);
            0
        }
        5 => u64::from(crate::rio_paste_is_safe(args[0] as u32)),
        6 => u64::from(crate::rio_key(
            args[0] as u32,
            args[1] as u32,
            args[2] as u32,
            args[3] as u32,
            args[4] as u32,
            args[5] as u32,
            args[6] as u32,
        )),
        7 => u64::from(crate::rio_mouse_button(
            args[0] as u32,
            args[1] as u32,
            args[2] as u32,
            args[3] as u32,
            args[4] as u32,
        )),
        8 => u64::from(crate::rio_mouse_motion(
            args[0] as u32,
            args[1] as u32,
            args[2] as u32,
            args[3] as u32,
        )),
        9 => u64::from(crate::rio_scroll_wheel(
            args[0] as i32,
            args[1] as u32,
            args[2] as u32,
            args[3] as u32,
        )),
        10 => {
            crate::rio_scroll(args[0] as i32);
            0
        }
        11 => {
            crate::rio_set_focus(args[0] as u32);
            0
        }
        12 => {
            crate::rio_set_alt_is_meta(args[0] as u32);
            0
        }
        13 => {
            crate::rio_set_grapheme_clustering(args[0] as u32);
            0
        }
        14 => {
            crate::rio_resize(
                args[0] as u32,
                args[1] as u32,
                args[2] as u32,
                args[3] as u32,
            );
            0
        }
        15 => u64::from(crate::rio_mode_bits()),
        16 => {
            crate::rio_selection_begin(
                args[0] as i32,
                args[1] as i32,
                args[2] as u32,
                args[3] as u32,
            );
            0
        }
        17 => {
            crate::rio_selection_update(args[0] as i32, args[1] as i32, args[2] as u32);
            0
        }
        18 => {
            crate::rio_selection_clear();
            0
        }
        19 => crate::rio_selection_text(),
        20 => crate::rio_dump(),
        21 => crate::rio_serialize(),
        22 => crate::rio_working_dir(),
        23 => crate::rio_search(args[0] as u32, args[1] as u32),
        24 => crate::rio_url_at(args[0] as u32, args[1] as u32),
        25 => crate::rio_frame(),
        26 => crate::rio_images(
            f32::from_bits(args[0] as u32),
            f32::from_bits(args[1] as u32),
        ),
        27 => crate::rio_image_rgba(args[0] as u32, args[1]),
        28 => crate::rio_screen_text(),
        _ => panic!("unknown op"),
    }
}
