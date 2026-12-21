//! The only unsafe boundary. Layouts and ownership match sdk/native/nexus.h.

use crate::{Host, Problem, Request, Response, INTERNAL, INVALID};
use serde_json::{json, Value};
use std::ffi::{c_char, c_void, CStr};
use std::panic::catch_unwind;
use std::ptr;
use std::sync::Mutex;

const ABI: u32 = 1;
const METHOD_MAX: usize = 128;
const MAX: usize = 4 * 1024 * 1024;

#[repr(C)]
#[derive(Default)]
struct Buffer {
    ptr: *mut c_void,
    len: usize,
}

type HostCall =
    unsafe extern "C" fn(*mut c_void, *const c_char, *const u8, usize, *mut Buffer) -> i32;
type Free = unsafe extern "C" fn(*mut c_void, usize);
type Dispatch = fn(&dyn Host, &str, Value) -> Result<Value, Problem>;
pub enum Handle {
    Http(fn(&dyn Host, Request) -> Response),
    Events(&'static [&'static str], Dispatch),
}

#[repr(C)]
pub struct HostApi {
    abi_version: u32,
    ctx: *mut c_void,
    call: Option<HostCall>,
    free: Option<Free>,
}

#[repr(C)]
pub struct PluginApi {
    abi_version: u32,
    call: unsafe extern "C" fn(*const c_char, *const u8, usize, *mut Buffer) -> i32,
    free: Free,
    shutdown: extern "C" fn(),
}

pub(crate) struct Callbacks {
    ctx: *mut c_void,
    call: HostCall,
    free: Free,
}

// SAFETY: The copied table can move between entries. Invoke it synchronously
// on the current entry thread only. Workers have no host callback scope.
unsafe impl Send for Callbacks {}

impl Callbacks {
    pub(crate) fn call(&self, method: &CStr, input: Value) -> Result<Value, Problem> {
        if !(1..=METHOD_MAX).contains(&method.to_bytes().len()) {
            return Err(INTERNAL);
        }
        let bytes = serde_json::to_vec(&input).map_err(|_| INTERNAL)?;
        if bytes.len() > 1024 * 1024
            && matches!(
                method.to_bytes(),
                b"storage.set" | b"storage.commit" | b"references.set"
            )
        {
            return Err(Problem(413, "HTTP_PAYLOAD_TOO_LARGE"));
        }
        self.invoke_bytes(method, &bytes, |data| {
            serde_json::from_slice(data).map_err(|_| INTERNAL)
        })
    }

    pub(crate) fn invoke_bytes<T>(
        &self,
        method: &CStr,
        bytes: &[u8],
        decode: impl FnOnce(&[u8]) -> Result<T, Problem>,
    ) -> Result<T, Problem> {
        if bytes.len() > MAX {
            return Err(INTERNAL);
        }
        let mut out = Buffer::default();
        // SAFETY: Method and request are valid through the synchronous call.
        // The host owns the response allocation until its free function runs.
        unsafe {
            let rc = (self.call)(
                self.ctx,
                method.as_ptr(),
                bytes.as_ptr(),
                bytes.len(),
                &mut out,
            );
            if out.ptr.is_null() {
                return Err(INTERNAL);
            }
            let result = if rc == 0 && out.len <= MAX {
                decode(std::slice::from_raw_parts(out.ptr.cast(), out.len))
            } else {
                Err(INTERNAL)
            };
            (self.free)(out.ptr, out.len);
            result
        }
    }
}

struct Plugin {
    host: Callbacks,
    id: &'static str,
    version: &'static str,
    handle: Handle,
}

// One instance per library image. Preserve read-modify-write ordering even
// if the host dispatches multiple calls concurrently.
enum Image {
    Ready,
    Active(Plugin),
    Stopped,
    Retired,
}

static INSTANCE: Mutex<Image> = Mutex::new(Image::Ready);

/// # Safety
/// Both pointers must be valid as specified by nexus_plugin_init in nexus.h.
pub unsafe fn init(
    host: *const HostApi,
    plugin: *mut PluginApi,
    id: &'static str,
    version: &'static str,
    handle: Handle,
) -> i32 {
    let Some(api) = (unsafe { host.as_ref() }) else {
        return -1;
    };
    if api.abi_version != ABI || plugin.is_null() {
        return -1;
    }
    let (Some(callback), Some(release)) = (api.call, api.free) else {
        return -1;
    };
    let Ok(mut instance) = INSTANCE.lock() else {
        return -1;
    };
    if !matches!(*instance, Image::Ready) {
        return -1;
    }
    *instance = Image::Active(Plugin {
        host: Callbacks {
            ctx: api.ctx,
            call: callback,
            free: release,
        },
        id,
        version,
        handle,
    });
    unsafe {
        plugin.write(PluginApi {
            abi_version: ABI,
            call,
            free,
            shutdown,
        })
    };
    0
}

fn dispatch(method: &[u8], input: &[u8]) -> Option<Box<[u8]>> {
    let guard = INSTANCE.lock().ok()?;
    let Image::Active(plugin) = &*guard else {
        return None;
    };
    let methods: &[&str] = match plugin.handle {
        Handle::Http(_) => &["http.handle"],
        Handle::Events(methods, _) => methods,
    };
    let name = std::str::from_utf8(method).ok()?;
    let value = if name == "plugin.register" {
        json!({
            "schemaVersion":1, "pluginId":plugin.id, "version":plugin.version,
            "methods":methods
        })
    } else if methods.contains(&name) {
        let request = serde_json::from_slice(input).map_err(|_| INVALID);
        let reply = match plugin.handle {
            Handle::Http(handler) => request
                .and_then(|value| serde_json::from_value(value).map_err(|_| INVALID))
                .and_then(|req| handler(&plugin.host, req))
                .map(|(status, body)| json!({"status":status,"body":body})),
            Handle::Events(_, handler) => request.and_then(|v| handler(&plugin.host, name, v)),
        };
        reply.unwrap_or_else(|Problem(status, code)| match name {
            "ws.handle" => json!({"close":1011}),
            "stream.handle" => json!({"error":code,"done":true}),
            _ => json!({"status":status,"body":{"code":code}}),
        })
    } else {
        return None;
    };
    let bytes = serde_json::to_vec(&value).ok()?;
    (bytes.len() <= MAX).then(|| bytes.into_boxed_slice())
}

unsafe extern "C" fn call(
    method: *const c_char,
    input: *const u8,
    len: usize,
    output: *mut Buffer,
) -> i32 {
    let Some(out) = (unsafe { output.as_mut() }) else {
        return -1;
    };
    *out = Buffer::default();
    if method.is_null() || len > MAX || (input.is_null() && len > 0) {
        return -1;
    }
    // SAFETY: Host provides a C string and len borrowed bytes for this call.
    let method = unsafe { CStr::from_ptr(method) }.to_bytes();
    if !(1..=METHOD_MAX).contains(&method.len()) {
        return -1;
    }
    let bytes = if len == 0 {
        &[]
    } else {
        unsafe { std::slice::from_raw_parts(input, len) }
    };
    let Ok(Some(response)) = catch_unwind(|| dispatch(method, bytes)) else {
        return -1;
    };
    out.len = response.len();
    out.ptr = Box::into_raw(response).cast();
    0
}

unsafe extern "C" fn free(data: *mut c_void, len: usize) {
    if !data.is_null() {
        // SAFETY: The caller returns the original pointer and length exactly once.
        unsafe {
            drop(Box::from_raw(ptr::slice_from_raw_parts_mut(
                data.cast::<u8>(),
                len,
            )))
        }
    }
}

extern "C" fn shutdown() {
    // Drop every old callback even if a panic poisoned the image.
    let mut image = INSTANCE.lock().unwrap_or_else(|e| e.into_inner());
    if matches!(*image, Image::Active(_)) {
        *image = Image::Stopped;
    }
}

pub fn reset(hook: fn() -> bool) -> i32 {
    reset_image(&INSTANCE, hook)
}

fn reset_image(instance: &Mutex<Image>, hook: fn() -> bool) -> i32 {
    {
        // Poison still allows one best-effort cleanup after shutdown.
        // Never clear the poison: the final lock must reject reuse.
        let mut image = instance.lock().unwrap_or_else(|e| e.into_inner());
        if !matches!(*image, Image::Stopped) {
            return -1;
        }
        // Consume this shutdown exactly once. No callbacks or concurrent
        // init can enter while the plugin drains its own state.
        *image = Image::Retired;
    }
    if !matches!(catch_unwind(hook), Ok(true)) {
        return -1;
    }
    let Ok(mut image) = instance.lock() else {
        return -1;
    };
    *image = Image::Ready;
    0
}

#[cfg(test)]
mod tests;

#[cfg(unix)]
impl Callbacks {
    pub(crate) fn take_input(&self, id: &[u8]) -> Result<std::fs::File, Problem> {
        use std::os::fd::FromRawFd;
        let fd = self.invoke_bytes(c"stream.pipe", id, |v| {
            Ok(i32::from_le_bytes(v.try_into().map_err(|_| INTERNAL)?))
        })?;
        if fd < 0 {
            return Err(INTERNAL);
        }
        // SAFETY: stream.pipe transfers one fresh, owned read descriptor.
        Ok(unsafe { std::fs::File::from_raw_fd(fd) })
    }
}
