//! Synchronous capabilities borrowed from the current plugin invocation.

use crate::{ffi, Problem, Response, INTERNAL, INVALID_RESPONSE};
use base64::{engine::general_purpose::STANDARD, Engine};
use serde::Serialize;
use serde_json::{json, Value};
use std::ffi::CStr;

pub trait Host {
    /// Raw callback transport. Plugin handlers should use the scoped methods below.
    fn invoke(&self, method: &CStr, input: Value) -> Result<Value, Problem>;

    fn uuid(&self) -> Result<String, Problem> {
        string(self.invoke(c"host.uuid", json!({}))?, "id")
    }
}

impl Host for ffi::Callbacks {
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

    pub fn upload(&self) -> Upload<'_> {
        Upload(self)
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

pub struct Rpc<'a>(&'a dyn Host);

impl Rpc<'_> {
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

pub struct Upload<'a>(&'a dyn Host);

#[derive(Debug, PartialEq)]
pub struct UploadChunk {
    pub data: Vec<u8>,
    pub done: bool,
}

impl Upload<'_> {
    /// A final chunk may still contain bytes.
    pub fn read(&self, id: &str) -> Result<UploadChunk, Problem> {
        let reply = self.0.invoke(c"upload.read", json!({"id":id}))?;
        let done = reply["done"].as_bool().ok_or(INTERNAL)?;
        let data = STANDARD
            .decode(reply["data"].as_str().ok_or(INTERNAL)?)
            .map_err(|_| INTERNAL)?;
        if data.is_empty() && !done {
            return Err(INTERNAL);
        }
        Ok(UploadChunk { data, done })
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
    /// Requires an explicit account-read grant from the host.
    pub fn account(&self) -> Result<String, Problem> {
        string(self.0.invoke(c"auth.account", json!({}))?, "username")
    }
}

#[cfg(test)]
mod tests;
