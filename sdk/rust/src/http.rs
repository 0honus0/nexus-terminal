//! HTTP body adapters. Only the current invocation may read a request body.
use crate::{Host, Problem, Request, INTERNAL, INVALID};

use serde::de::DeserializeOwned;
use serde_json::{json, Value};
use std::collections::HashMap;
use std::io::{self, BufReader, Cursor, Read};

pub struct RequestReader<'a> {
    host: &'a dyn Host,
    upload: &'a str,
    buffer: Cursor<Vec<u8>>,
    done: bool,
    failed: bool,
}

impl Request {
    /// Read a binary or streamed HTTP body in order. Inline JSON is already parsed.
    pub fn reader<'a>(&'a self, host: &'a dyn Host) -> Result<RequestReader<'a>, Problem> {
        if !self.body.is_null() {
            return Err(INVALID);
        }
        Ok(RequestReader {
            host,
            upload: &self.upload,
            buffer: Cursor::default(),
            done: self.upload.is_empty(),
            failed: false,
        })
    }

    /// Collect a size-limited binary body. Large bodies should be consumed with reader().
    pub fn bytes(&self, host: &dyn Host, limit: usize) -> Result<Vec<u8>, Problem> {
        let mut data = Vec::new();
        self.reader(host)?
            .take(limit.saturating_add(1) as u64)
            .read_to_end(&mut data)
            .map_err(|_| INVALID)?;
        if data.len() > limit {
            return Err(Problem(413, "HTTP_PAYLOAD_TOO_LARGE"));
        }
        Ok(data)
    }

    /// Deserialize inline JSON or decode a streamed JSON request incrementally.
    pub fn json<T: DeserializeOwned>(&self, host: &dyn Host) -> Result<T, Problem> {
        if !self.upload.is_empty() {
            return serde_json::from_reader(BufReader::new(self.reader(host)?))
                .map_err(|_| INVALID);
        }
        T::deserialize(&self.body).map_err(|_| INVALID)
    }
}

impl dyn Host + '_ {
    pub fn input(&self) -> RequestReader<'_> {
        RequestReader {
            host: self,
            upload: "",
            buffer: Cursor::default(),
            done: false,
            failed: false,
        }
    }
    pub fn output(&self, bytes: &[u8]) -> Result<(), Problem> {
        self.binary(c"stream.push", bytes).map(|_| ())
    }
}

impl Read for RequestReader<'_> {
    fn read(&mut self, out: &mut [u8]) -> io::Result<usize> {
        if out.is_empty() {
            return Ok(0);
        }
        if self.failed {
            return Err(io::Error::from(io::ErrorKind::InvalidData));
        }
        if !self.done && self.buffer.position() == self.buffer.get_ref().len() as u64 {
            self.failed = true;
            let raw = self
                .host
                .binary(c"stream.pull", self.upload.as_bytes())
                .map_err(|_| io::Error::other("HTTP_BODY_READ"))?;
            if raw.is_empty() || raw[0] > 1 || raw.len() == 1 && raw[0] == 0 {
                return Err(io::ErrorKind::InvalidData.into());
            }
            let done = raw[0] == 1;
            self.buffer = Cursor::new(raw);
            self.buffer.set_position(1);
            self.failed = false;
            self.done = done;
        }
        self.buffer.read(out)
    }
}

/// Register and route this event alongside http.handle for streamed responses.
pub const RESPONSE_BODY: &str = "stream.handle";

/// HTTP owns the wire identifiers. Plugins own their sources and resource budgets.
pub struct Bodies<T>(HashMap<String, T>);

impl<T> Default for Bodies<T> {
    fn default() -> Self {
        Self(HashMap::new())
    }
}

/// A reservation can be dropped without publishing the response.
pub struct PendingBody(String);

pub struct Part {
    data: Vec<u8>,
    forwarded: bool,
    done: bool,
}

impl Part {
    pub fn forwarded(done: bool) -> Self {
        Self {
            data: Vec::new(),
            done,
            forwarded: true,
        }
    }
    pub fn owned(data: Vec<u8>, done: bool) -> Self {
        Self {
            data,
            done,
            forwarded: false,
        }
    }

    pub fn new(bytes: &[u8], done: bool) -> Self {
        Self {
            data: bytes.to_vec(),
            forwarded: false,
            done,
        }
    }
}

impl<T> Bodies<T> {
    pub fn values(&self) -> impl ExactSizeIterator<Item = &T> {
        self.0.values()
    }
    pub fn retain(&mut self, mut keep: impl FnMut(&mut T) -> bool) {
        self.0.retain(|_, body| keep(body));
    }

    /// Attach a source to a successful HTTP response.
    pub fn stream(
        &mut self,
        host: &dyn Host,
        status: u16,
        headers: Value,
        source: T,
    ) -> Result<Value, Problem> {
        let pending = self.reserve(host)?;
        self.respond(pending, json!({"status":status,"headers":headers}), source)
    }

    pub fn reserve(&self, host: &dyn Host) -> Result<PendingBody, Problem> {
        let id = host.uuid()?;
        if id.is_empty() || self.0.contains_key(&id) {
            return Err(INTERNAL);
        }
        Ok(PendingBody(id))
    }

    pub fn respond(
        &mut self,
        pending: PendingBody,
        mut response: Value,
        source: T,
    ) -> Result<Value, Problem> {
        if !response["status"]
            .as_u64()
            .is_some_and(|s| (200..300).contains(&s) && s != 204 && s != 205)
            || ["body", "data", "stream"]
                .iter()
                .any(|k| !response[*k].is_null())
            || self.0.contains_key(&pending.0)
        {
            return Err(INTERNAL);
        }
        response["stream"] = json!(pending.0);
        self.0.insert(pending.0, source);
        Ok(response)
    }

    pub fn cancel(&mut self, response: &Value) {
        if let Some(id) = response["stream"].as_str() {
            self.0.remove(id);
        }
    }

    /// Completion, errors and early close all release the source. Late closes are harmless.
    pub fn handle(
        &mut self,
        host: &dyn Host,
        input: Value,
        action: impl FnOnce(&mut T, BodyEvent) -> Result<Part, Problem>,
    ) -> Result<Value, Problem> {
        let id = input["id"]
            .as_str()
            .filter(|s| !s.is_empty())
            .ok_or(INVALID)?;
        let event = match input["event"].as_str() {
            Some("close") => BodyEvent::Close,
            Some("read") => BodyEvent::Read,
            _ => return Err(INVALID),
        };
        let Some(body) = self.0.get_mut(id) else {
            return if event == BodyEvent::Close {
                Ok(json!({"done":true}))
            } else {
                Err(INTERNAL)
            };
        };
        let result = action(body, event).and_then(|part| {
            if event == BodyEvent::Close {
                return Ok((true, json!({"done":true})));
            }
            if !part.done && !part.forwarded && part.data.is_empty() {
                return Err(INTERNAL);
            }
            if !part.data.is_empty() {
                host.binary(c"stream.push", &part.data)?;
            }
            Ok((part.done, json!({"done":part.done})))
        });
        if !matches!(result, Ok((false, _))) {
            self.0.remove(id);
        }
        result.map(|(_, reply)| reply)
    }
}

#[derive(Clone, Copy, PartialEq, Eq)]
pub enum BodyEvent {
    Read,
    Close,
}

impl<T: Read> Bodies<T> {
    /// For ordinary readers the caller can reuse one scratch buffer across callbacks.
    pub fn read(
        &mut self,
        host: &dyn Host,
        input: Value,
        buffer: &mut [u8],
    ) -> Result<Value, Problem> {
        self.handle(host, input, |source, event| {
            if event == BodyEvent::Close {
                return Ok(Part::new(&[], true));
            }
            if buffer.is_empty() {
                return Err(INTERNAL);
            }
            let count = source.read(buffer).map_err(|_| INTERNAL)?;
            Ok(Part::new(&buffer[..count], count == 0))
        })
    }
}

/// An owned, backpressured request body for a worker on a Tokio runtime.
/// A closed descriptor without the terminal frame is an interrupted request.
#[cfg(all(unix, feature = "tokio"))]
pub struct AsyncInput {
    pipe: tokio::net::unix::pipe::Receiver,
    done: bool,
}

#[cfg(all(unix, feature = "tokio"))]
impl AsyncInput {
    pub fn open(host: &dyn Host, id: &str) -> Result<Self, Problem> {
        let pipe = tokio::net::unix::pipe::Receiver::from_file(host.take_input(id)?)
            .map_err(|_| INTERNAL)?;
        Ok(Self { pipe, done: false })
    }

    /// Reuse the buffer across blocks. Returns false only on a clean EOF.
    pub async fn next(&mut self, buffer: &mut Vec<u8>) -> io::Result<bool> {
        use tokio::io::AsyncReadExt;
        buffer.clear();
        if self.done {
            return Ok(false);
        }
        let n = self.pipe.read_u32_le().await? as usize;
        if n > 256 << 10 {
            return Err(io::ErrorKind::InvalidData.into());
        }
        if n == 0 {
            self.done = true;
            return Ok(false);
        }
        buffer.resize(n, 0);
        self.pipe.read_exact(buffer).await?;
        Ok(true)
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    #[derive(Default)]
    struct Fixture(std::cell::RefCell<Vec<u8>>);
    impl Host for Fixture {
        fn binary(&self, method: &std::ffi::CStr, input: &[u8]) -> Result<Vec<u8>, Problem> {
            assert_eq!(method, c"stream.push");
            self.0.replace(input.to_vec());
            Ok(vec![])
        }
        fn invoke(&self, _: &std::ffi::CStr, _: Value) -> Result<Value, Problem> {
            Ok(json!({"id":"body"}))
        }
    }
    #[test]
    fn readers_are_released_on_end_error_or_cancel() {
        let host = Fixture::default();
        let mut bodies = Bodies::default();
        let open = |b: &mut Bodies<_>| {
            b.stream(&host, 200, json!({}), Cursor::new(b"hello"))
                .unwrap()
        };
        let response = open(&mut bodies);
        assert_eq!(response["stream"], "body");
        assert!(bodies.reserve(&host).is_err());
        let read = json!({"event":"read","id":"body"});
        let mut buffer = [0; 3];
        for bytes in ["hel", "lo", ""] {
            assert_eq!(
                bodies.read(&host, read.clone(), &mut buffer).unwrap(),
                json!({"done":bytes.is_empty()})
            );
            assert_eq!(host.0.take(), bytes.as_bytes());
        }
        assert_eq!(bodies.values().len(), 0);
        open(&mut bodies);
        assert!(bodies
            .handle(&host, read.clone(), |_, _| Err(INTERNAL))
            .is_err());
        open(&mut bodies);
        assert!(bodies
            .handle(&host, read.clone(), |_, _| Ok(Part::new(&[], false)))
            .is_err());
        open(&mut bodies);
        for _ in 0..2 {
            bodies
                .read(&host, json!({"event":"close","id":"body"}), &mut buffer)
                .unwrap();
        }
        assert!(bodies.read(&host, read, &mut buffer).is_err());
        let pending = open(&mut bodies);
        bodies.cancel(&pending);
        assert_eq!(bodies.values().len(), 0);
    }
}
