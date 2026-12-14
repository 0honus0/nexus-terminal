use super::*;
use std::mem::MaybeUninit;
use std::sync::atomic::{AtomicUsize, Ordering};

static FREES: AtomicUsize = AtomicUsize::new(0);
static RESETS: AtomicUsize = AtomicUsize::new(0);

crate::export_http!("demo", handle, reset = reset_hook);

fn reset_hook() -> bool {
    RESETS.fetch_add(1, Ordering::SeqCst);
    // No live callback and no second reset, even while the hook runs.
    assert!(dispatch(b"http.handle", br#"{"method":"GET","path":"/read"}"#).is_none());
    assert_ne!(nexus_plugin_reset(), 0);
    true
}

unsafe extern "C" fn host_call(
    ctx: *mut c_void,
    method: *const c_char,
    _: *const u8,
    _: usize,
    out: *mut Buffer,
) -> i32 {
    let ok = unsafe { CStr::from_ptr(method) } == c"storage.get";
    let value: &[u8] = if ctx.is_null() {
        br#"{"value":"ok"}"#
    } else {
        br#"{"value":"next"}"#
    };
    let bytes = value.to_vec().into_boxed_slice();
    unsafe {
        out.write(Buffer {
            len: bytes.len(),
            ptr: Box::into_raw(bytes).cast(),
        })
    };
    if ok {
        0
    } else {
        -1
    }
}

unsafe extern "C" fn release(ptr: *mut c_void, len: usize) {
    FREES.fetch_add(1, Ordering::SeqCst);
    unsafe {
        free(ptr, len);
    }
}

fn handle(host: &dyn Host, req: Request) -> Response {
    match req.path.as_str() {
        "/read" => Ok((200, host.get("key")?)),
        "/panic" => panic!("handler failed"),
        "/large" => {
            host.set("key", &json!("x".repeat(1024 * 1024)))?;
            Ok((200, Value::Null))
        }
        _ => Ok((200, json!(host.uuid()?))),
    }
}

fn invoke(api: &PluginApi, method: &CStr, input: &[u8]) -> Option<Value> {
    let mut output = Buffer::default();
    unsafe {
        let rc = (api.call)(method.as_ptr(), input.as_ptr(), input.len(), &mut output);
        if rc != 0 {
            assert!(output.ptr.is_null());
            return None;
        }
        let result =
            serde_json::from_slice(std::slice::from_raw_parts(output.ptr.cast(), output.len))
                .unwrap();
        (api.free)(output.ptr, output.len);
        Some(result)
    }
}

#[test]
fn cancellation_requires_an_explicit_active_request() {
    struct Probe(Option<Value>);

    impl Host for Probe {
        fn invoke(&self, method: &CStr, input: Value) -> Result<Value, Problem> {
            assert_eq!(method, c"request.cancelled");
            assert_eq!(input, json!({}));
            self.0.clone().ok_or(INTERNAL)
        }

        fn get(&self, _: &str) -> Result<Value, Problem> {
            unreachable!()
        }

        fn set(&self, _: &str, _: &Value) -> Result<(), Problem> {
            unreachable!()
        }

        fn uuid(&self) -> Result<String, Problem> {
            unreachable!()
        }
    }

    assert!(Probe(None).cancelled());
    assert!(Probe(Some(json!({}))).cancelled());
    assert!(Probe(Some(json!({"cancelled":"false"}))).cancelled());
    assert!(Probe(Some(json!({"cancelled":true}))).cancelled());
    assert!(!Probe(Some(json!({"cancelled":false}))).cancelled());
}

#[test]
fn abi_lifecycle_and_callback_ownership() {
    let mut host = HostApi {
        abi_version: 0,
        ctx: ptr::null_mut(),
        call: Some(host_call),
        free: Some(release),
    };
    let callbacks = Callbacks {
        ctx: host.ctx,
        call: host_call,
        free: release,
    };
    let long = std::ffi::CString::new("x".repeat(METHOD_MAX + 1)).unwrap();
    for method in [c"", long.as_c_str()] {
        assert_eq!(callbacks.call(method, json!({})), Err(INTERNAL));
    }
    for method in [c"storage.set", c"storage.commit", c"references.set"] {
        let input = json!({"value":"x".repeat(1024 * 1024)});
        assert_eq!(
            callbacks.call(method, input),
            Err(Problem(413, "HTTP_PAYLOAD_TOO_LARGE"))
        );
    }
    assert_eq!(FREES.load(Ordering::SeqCst), 0);
    let mut slot = MaybeUninit::<PluginApi>::uninit();
    assert_ne!(nexus_plugin_reset(), 0);
    let api = unsafe {
        assert_ne!(nexus_plugin_init(&host, slot.as_mut_ptr()), 0);
        host.abi_version = ABI;
        assert_eq!(nexus_plugin_init(&host, slot.as_mut_ptr()), 0);
        slot.assume_init()
    };
    assert_ne!(nexus_plugin_reset(), 0);
    assert_eq!(RESETS.load(Ordering::SeqCst), 0);
    assert_eq!(api.abi_version, ABI);
    let registration = invoke(&api, c"plugin.register", b"{}").unwrap();
    assert_eq!(
        registration,
        json!({"pluginId":"demo","version":env!("CARGO_PKG_VERSION"),"schemaVersion":1,"methods":["http.handle"]})
    );
    let http = |input: &[u8]| invoke(&api, c"http.handle", input).unwrap();
    assert_eq!(http(b"{}")["status"], 400);
    assert_eq!(
        http(br#"{"method":"GET","path":"/read"}"#),
        json!({"status":200,"body":"ok"})
    );
    assert_eq!(http(br#"{"method":"GET","path":"/fail"}"#)["status"], 500);
    assert_eq!(http(br#"{"method":"GET","path":"/large"}"#)["status"], 413);
    assert_eq!(FREES.load(Ordering::SeqCst), 2);
    assert!(invoke(&api, c"unknown", b"{}").is_none());
    (api.shutdown)();
    (api.shutdown)();
    assert!(invoke(&api, c"plugin.register", b"{}").is_none());

    let mut slot = MaybeUninit::<PluginApi>::uninit();
    host.ctx = ptr::addr_of!(FREES).cast_mut().cast();
    assert_ne!(unsafe { nexus_plugin_init(&host, slot.as_mut_ptr()) }, 0);
    assert_eq!(nexus_plugin_reset(), 0);
    assert_ne!(nexus_plugin_reset(), 0);
    assert_eq!(RESETS.load(Ordering::SeqCst), 1);
    assert!(invoke(&api, c"plugin.register", b"{}").is_none());
    let next = unsafe {
        assert_eq!(nexus_plugin_init(&host, slot.as_mut_ptr()), 0);
        slot.assume_init()
    };
    assert_eq!(
        invoke(&next, c"http.handle", br#"{"method":"GET","path":"/read"}"#),
        Some(json!({"status":200,"body":"next"}))
    );
    assert_eq!(FREES.load(Ordering::SeqCst), 3);

    // Poisoned images run cleanup once after shutdown, but never reopen.
    assert!(invoke(
        &next,
        c"http.handle",
        br#"{"method":"GET","path":"/panic"}"#
    )
    .is_none());
    assert_ne!(nexus_plugin_reset(), 0);
    assert_eq!(RESETS.load(Ordering::SeqCst), 1);
    (next.shutdown)();
    assert_ne!(nexus_plugin_reset(), 0);
    assert_eq!(RESETS.load(Ordering::SeqCst), 2);
    (next.shutdown)();
    assert_ne!(nexus_plugin_reset(), 0);
    assert_eq!(RESETS.load(Ordering::SeqCst), 2);
    assert_ne!(
        unsafe { nexus_plugin_init(&host, MaybeUninit::uninit().as_mut_ptr()) },
        0
    );
}

#[test]
fn rejected_or_panicking_reset_permanently_retires_the_image() {
    let hooks: [fn() -> bool; 2] = [|| false, || panic!("reset failed")];
    for hook in hooks {
        let image = Mutex::new(Image::Stopped);
        assert_ne!(reset_image(&image, hook), 0);
        assert_ne!(reset_image(&image, || true), 0);
        assert!(matches!(*image.lock().unwrap(), Image::Retired));
    }
}

#[test]
fn overlapping_resets_cannot_both_run_the_hook() {
    use std::sync::{Barrier, LazyLock};
    static HANDOFF: LazyLock<Barrier> = LazyLock::new(|| Barrier::new(2));
    let image = Mutex::new(Image::Stopped);
    std::thread::scope(|scope| {
        let worker = scope.spawn(|| {
            reset_image(&image, || {
                HANDOFF.wait();
                HANDOFF.wait();
                true
            })
        });
        HANDOFF.wait();
        let duplicate = reset_image(&image, || true);
        HANDOFF.wait();
        assert_ne!(duplicate, 0);
        assert_eq!(worker.join().unwrap(), 0);
    });
    assert!(matches!(*image.lock().unwrap(), Image::Ready));
}
