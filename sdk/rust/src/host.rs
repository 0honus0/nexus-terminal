//! Synchronous capabilities borrowed from the current plugin invocation.

use crate::{ffi, Problem, Response, INTERNAL, INVALID_RESPONSE};
use serde::Serialize;
use serde_json::{json, Value};
use std::ffi::CStr;

pub trait Host {
    /// Raw callback transport. Plugin handlers should use the scoped methods below.
    fn invoke(&self, method: &CStr, input: Value) -> Result<Value, Problem>;

    #[doc(hidden)]
    fn binary(&self, _method: &CStr, _input: &[u8]) -> Result<Vec<u8>, Problem> {
        Err(INTERNAL)
    }

    /// Claim the current HTTP or RPC input for a worker. Only the descriptor
    /// crosses the invocation boundary. The host never exports its callback.
    fn take_input(&self, _id: &str) -> Result<std::fs::File, Problem> {
        Err(INTERNAL)
    }

    fn uuid(&self) -> Result<String, Problem> {
        string(self.invoke(c"host.uuid", json!({}))?, "id")
    }
}

impl Host for ffi::Callbacks {
    fn binary(&self, method: &CStr, input: &[u8]) -> Result<Vec<u8>, Problem> {
        self.invoke_bytes(method, input, |data| Ok(data.to_vec()))
    }
    #[cfg(unix)]
    fn take_input(&self, id: &str) -> Result<std::fs::File, Problem> {
        ffi::Callbacks::take_input(self, id.as_bytes())
    }

    fn invoke(&self, method: &CStr, input: Value) -> Result<Value, Problem> {
        self.call(method, input)
    }
}

impl dyn Host + '_ {
    pub fn storage(&self) -> Storage<'_> {
        Storage(self)
    }

    pub fn secret(&self) -> Secret<'_> {
        Secret(self)
    }

    pub fn rpc(&self) -> Rpc<'_> {
        Rpc(self)
    }

    pub fn state(&self) -> State<'_> {
        State(self)
    }

    pub fn request(&self) -> RequestContext<'_> {
        RequestContext(self)
    }

    pub fn crypto(&self) -> Crypto<'_> {
        Crypto(self)
    }

    pub fn references(&self) -> References<'_> {
        References(self)
    }

    pub fn auth(&self) -> Auth<'_> {
        Auth(self)
    }
}

// Missing fields are protocol errors, even for nullable values.
fn field(mut reply: Value, key: &str) -> Result<Value, Problem> {
    reply.get_mut(key).map(Value::take).ok_or(INTERNAL)
}

fn string(reply: Value, key: &str) -> Result<String, Problem> {
    match field(reply, key)? {
        Value::String(s) => Ok(s),
        _ => Err(INTERNAL),
    }
}

pub struct Storage<'a>(&'a dyn Host);

/// One private record changed atomically with a JSON value. None deletes it.
#[derive(Serialize)]
pub struct SecretChange {
    pub id: String,
    pub value: Option<String>,
}

impl Storage<'_> {
    /// A missing key returns explicit JSON null.
    pub fn get(&self, key: &str) -> Result<Value, Problem> {
        field(self.0.invoke(c"storage.get", json!({"key":key}))?, "value")
    }

    pub fn set(&self, key: &str, value: &Value) -> Result<(), Problem> {
        self.0
            .invoke(c"storage.set", json!({"key":key,"value":value}))?;
        Ok(())
    }

    pub fn delete(&self, key: &str) -> Result<(), Problem> {
        self.0.invoke(c"storage.delete", json!({"key":key}))?;
        Ok(())
    }

    pub fn commit(&self, key: &str, value: &Value, secret: SecretChange) -> Result<(), Problem> {
        self.0.invoke(
            c"storage.commit",
            json!({"key":key,"value":value,"secret":secret}),
        )?;
        Ok(())
    }
}

pub struct Secret<'a>(&'a dyn Host);

impl Secret<'_> {
    pub fn get(&self, id: &str) -> Result<Option<String>, Problem> {
        match field(self.0.invoke(c"secret.get", json!({"id":id}))?, "value")? {
            Value::Null => Ok(None),
            Value::String(value) => Ok(Some(value)),
            _ => Err(INTERNAL),
        }
    }
}

/// A block, or a handoff of the unconsumed HTTP request body.
pub enum Input<'a> {
    Bytes(&'a [u8]),
    Request(&'a crate::Request),
}

pub struct Rpc<'a>(&'a dyn Host);

impl Rpc<'_> {
    /// Transfer a request body or a bounded byte block. Forward sends
    /// the provider's block straight into the calling response.
    pub fn stream(
        &self,
        plugin_id: &str,
        method: &str,
        input: Value,
        source: Input<'_>,
        forward: bool,
    ) -> Result<(u16, Value, Vec<u8>), Problem> {
        let mut meta = json!({"pluginId":plugin_id,"method":method,"forward":forward});
        meta["input"] = input;
        let data = match source {
            Input::Bytes(b) => b,
            Input::Request(r) if !r.upload.is_empty() && r.body.is_null() => {
                meta["upload"] = json!(r.upload);
                &[][..]
            }
            Input::Request(r) if r.upload.is_empty() && r.body.is_null() => &[][..],
            _ => return Err(crate::INVALID),
        };
        let mut wire = vec![0; 4];
        serde_json::to_writer(&mut wire, &meta).map_err(|_| INTERNAL)?;
        if wire.len().saturating_add(data.len()) > 4 << 20 {
            return Err(crate::INVALID);
        }
        let size = (wire.len() - 4) as u32;
        wire[..4].copy_from_slice(&size.to_le_bytes());
        wire.extend_from_slice(data);
        let mut out = self.0.binary(c"plugin.stream", &wire)?;
        let head = out.get(..4).ok_or(INVALID_RESPONSE)?;
        let n = u32::from_le_bytes(head.try_into().map_err(|_| INVALID_RESPONSE)?) as usize;
        if n > out.len() - 4 {
            return Err(INVALID_RESPONSE);
        }
        let mut reply: Value =
            serde_json::from_slice(&out[4..4 + n]).map_err(|_| INVALID_RESPONSE)?;
        let Some(status @ 200..=599) = reply["status"].as_u64() else {
            return Err(INVALID_RESPONSE);
        };
        out.drain(..4 + n);
        Ok((status as u16, reply["body"].take(), out))
    }

    /// A dependency's 4xx or 5xx response is still a successful callback.
    pub fn call(&self, plugin_id: &str, method: &str, input: Value) -> Response {
        let mut request = json!({"pluginId":plugin_id,"method":method});
        request["input"] = input;
        let mut reply = self.0.invoke(c"plugin.call", request)?;
        let Some(status @ 200..=599) = reply["status"].as_u64() else {
            return Err(INVALID_RESPONSE);
        };
        Ok((status as u16, reply["body"].take()))
    }
}

pub struct State<'a>(&'a dyn Host);

impl State<'_> {
    pub fn publish(&self, name: &str, state: Value) -> Result<(), Problem> {
        let mut request = json!({"name":name});
        request["state"] = state;
        self.0.invoke(c"state.publish", request)?;
        Ok(())
    }
}

pub struct RequestContext<'a>(&'a dyn Host);

impl RequestContext<'_> {
    /// Continue only when the host explicitly confirms the request is active.
    pub fn cancelled(&self) -> bool {
        !self
            .0
            .invoke(c"request.cancelled", json!({}))
            .is_ok_and(|reply| reply["cancelled"] == false)
    }
}

pub struct Crypto<'a>(&'a dyn Host);

impl Crypto<'_> {
    pub fn seal(&self, value: &str) -> Result<String, Problem> {
        string(
            self.0.invoke(c"crypto.seal", json!({"value":value}))?,
            "value",
        )
    }

    pub fn open(&self, value: &str) -> Result<String, Problem> {
        string(
            self.0.invoke(c"crypto.open", json!({"value":value}))?,
            "value",
        )
    }
}

pub struct References<'a>(&'a dyn Host);

impl References<'_> {
    pub fn get(&self) -> Result<Value, Problem> {
        field(self.0.invoke(c"references.get", json!({}))?, "value")
    }

    /// The host binds the direct caller. JSON null clears this pair.
    pub fn set(&self, value: Value) -> Result<(), Problem> {
        let mut request = json!({});
        request["value"] = value;
        self.0.invoke(c"references.set", request)?;
        Ok(())
    }

    pub fn list(&self) -> Result<Vec<Value>, Problem> {
        match field(self.0.invoke(c"references.list", json!({}))?, "values")? {
            Value::Array(values) => Ok(values),
            _ => Err(INTERNAL),
        }
    }
}

pub struct Auth<'a>(&'a dyn Host);

impl Auth<'_> {
    /// Available during an authenticated browser request.
    pub fn account(&self) -> Result<String, Problem> {
        string(self.0.invoke(c"auth.account", json!({}))?, "username")
    }
}

#[cfg(test)]
mod tests;
