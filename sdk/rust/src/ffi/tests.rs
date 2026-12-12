use super::*;
use std::mem::MaybeUninit;
use std::sync::atomic::{AtomicUsize, Ordering};

static FREES: AtomicUsize = AtomicUsize::new(0);

unsafe extern "C" fn host_call(
    _: *mut c_void,
    method: *const c_char,
    _: *const u8,
    _: usize,
    out: *mut Buffer,
) -> i32 {
    let ok = unsafe { CStr::from_ptr(method) } == c"storage.get";
    let bytes = br#"{"value":"ok"}"#.to_vec().into_boxed_slice();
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
fn abi_lifecycle_and_callback_ownership() {
    let mut host = HostApi {
        abi_version: 0,
        ctx: ptr::null_mut(),
        call: Some(host_call),
        free: Some(release),
    };
    let mut slot = MaybeUninit::<PluginApi>::uninit();
    let api = unsafe {
        assert_ne!(
            init(
                &host,
                slot.as_mut_ptr(),
                "demo",
                "1.2.3",
                Handle::Http(handle)
            ),
            0
        );
        host.abi_version = ABI;
        assert_eq!(
            init(
                &host,
                slot.as_mut_ptr(),
                "demo",
                "1.2.3",
                Handle::Http(handle)
            ),
            0
        );
        slot.assume_init()
    };
    assert_eq!(api.abi_version, ABI);
    let registration = invoke(&api, c"plugin.register", b"{}").unwrap();
    assert_eq!(
        registration,
        json!({"pluginId":"demo","version":"1.2.3","schemaVersion":1,"methods":["http.handle"]})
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
    assert!(invoke(&api, c"plugin.register", b"{}").is_none());
}
