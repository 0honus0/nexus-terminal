//! Nexus SDK for HTTP backends implementing the native C ABI.

#[doc(hidden)]
pub mod ffi;

use serde::Deserialize;
use serde_json::{json, Value};
use std::collections::BTreeMap;

#[derive(Default, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Request {
    pub method: String,
    pub path: String,
    #[serde(default)]
    pub query: BTreeMap<String, String>,
    #[serde(default)]
    pub body: Value,
    #[serde(default)]
    pub origin: String,
    #[serde(default)]
    pub session: String,
    #[serde(default)]
    pub headers: BTreeMap<String, String>,
    #[serde(default)]
    pub data: String,
    #[serde(default)]
    pub upload: String,
}

#[derive(Debug, PartialEq)]
pub struct Problem(pub u16, pub &'static str);

pub const INVALID: Problem = Problem(400, "HTTP_INVALID_REQUEST");
pub const NOT_FOUND: Problem = Problem(404, "HTTP_NOT_FOUND");
pub const INTERNAL: Problem = Problem(500, "HTTP_INTERNAL_ERROR");

pub type Response = Result<(u16, Value), Problem>;

/// Callbacks are scoped to the calling plugin. A missing key returns JSON null.
pub trait Host {
    fn invoke(&self, method: &std::ffi::CStr, input: Value) -> Result<Value, Problem>;
    fn get(&self, key: &str) -> Result<Value, Problem>;
    fn set(&self, key: &str, value: &Value) -> Result<(), Problem>;
    fn uuid(&self) -> Result<String, Problem>;

    /// Continue work only if the host confirms this request is still active.
    fn cancelled(&self) -> bool {
        !self
            .invoke(c"request.cancelled", json!({}))
            .is_ok_and(|reply| reply["cancelled"] == false)
    }
}

impl Host for ffi::Callbacks {
    fn invoke(&self, method: &std::ffi::CStr, input: Value) -> Result<Value, Problem> {
        self.call(method, input)
    }

    fn get(&self, key: &str) -> Result<Value, Problem> {
        self.call(c"storage.get", json!({"key":key}))?
            .get_mut("value")
            .map(Value::take)
            .ok_or(INTERNAL)
    }

    fn set(&self, key: &str, value: &Value) -> Result<(), Problem> {
        self.call(c"storage.set", json!({"key":key,"value":value}))?;
        Ok(())
    }

    fn uuid(&self) -> Result<String, Problem> {
        self.call(c"host.uuid", json!({}))?["id"]
            .as_str()
            .map(str::to_owned)
            .ok_or(INTERNAL)
    }
}

/// Export one HTTP backend from a cdylib, using its Cargo package version.
#[macro_export]
macro_rules! export_http {
    ($id:literal, $handle:path $(, reset = $reset:path)? $(,)?) => {
        $crate::export_plugin!($id, $crate::ffi::Handle::Http($handle) $(, reset = $reset)?);
    };
}

/// Export a backend with HTTP, WebSocket, streaming or lifecycle handlers.
#[macro_export]
macro_rules! export_plugin {
    ($id:literal, $methods:expr, $handle:path $(, reset = $reset:path)? $(,)?) => {
        $crate::export_plugin!($id, $crate::ffi::Handle::Events($methods, $handle) $(, reset = $reset)?);
    };
    ($id:literal, $handle:expr $(, reset = $reset:path)? $(,)?) => {
        /// # Safety
        /// Called by the Nexus native loader with valid ABI v1 host and output pointers.
        #[no_mangle]
        pub unsafe extern "C" fn nexus_plugin_init(
            host: *const $crate::ffi::HostApi,
            plugin: *mut $crate::ffi::PluginApi,
        ) -> i32 {
            let id = $id;
            let handle = $handle;
            unsafe { $crate::ffi::init(host, plugin, id, env!("CARGO_PKG_VERSION"), handle) }
        }

        $(
            /// The host may reuse this image only after shutdown and a successful reset.
            #[no_mangle]
            pub extern "C" fn nexus_plugin_reset() -> i32 {
                $crate::ffi::reset($reset)
            }
        )?
    };
}
