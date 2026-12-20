use super::*;

struct Probe(&'static CStr, Value, Option<Value>);

impl Host for Probe {
    fn binary(&self, method: &CStr, input: &[u8]) -> Result<Vec<u8>, Problem> {
        assert_eq!(method, self.0);
        assert_eq!(input, b"stream");
        Ok(serde_json::from_value(self.2.clone().unwrap()).unwrap())
    }
    fn invoke(&self, method: &CStr, input: Value) -> Result<Value, Problem> {
        assert_eq!(method, self.0);
        assert_eq!(input, self.1);
        self.2.clone().ok_or(INTERNAL)
    }
}

impl Probe {
    fn host(&self) -> &dyn Host {
        self
    }
}

#[test]
fn storage_and_secrets_preserve_null_and_atomic_writes() {
    for reply in [json!({}), json!({"value":null}), json!({"value":"record"})] {
        let expected = reply.get("value").cloned().ok_or(INTERNAL);
        let get = Probe(c"storage.get", json!({"key":"a"}), Some(reply.clone()));
        assert_eq!(get.host().storage().get("a"), expected);
        let secret = Probe(c"secret.get", json!({"id":"a"}), Some(reply));
        assert_eq!(
            secret.host().secret().get("a"),
            expected.map(|v| v.as_str().map(str::to_owned))
        );
    }

    let set = Probe(
        c"storage.set",
        json!({"key":"a","value":false}),
        Some(json!({})),
    );
    set.host().storage().set("a", &json!(false)).unwrap();
    let delete = Probe(c"storage.delete", json!({"key":"a"}), None);
    assert_eq!(delete.host().storage().delete("a"), Err(INTERNAL));
    for value in [Some(String::from("record")), None] {
        let commit = Probe(
            c"storage.commit",
            json!({"key":"a","value":1,"secret":{"id":"b","value":value}}),
            Some(json!({})),
        );
        commit
            .host()
            .storage()
            .commit(
                "a",
                &json!(1),
                SecretChange {
                    id: "b".into(),
                    value,
                },
            )
            .unwrap();
    }
}

#[test]
fn rpc_preserves_dependency_errors_and_distinguishes_invalid_replies() {
    let call = |reply| {
        Probe(
            c"plugin.call",
            json!({"pluginId":"provider","method":"read","input":{"x":1}}),
            reply,
        )
        .host()
        .rpc()
        .call("provider", "read", json!({"x":1}))
    };
    assert_eq!(
        call(Some(json!({"status":409,"body":{"code":"BUSY"}}))),
        Ok((409, json!({"code":"BUSY"})))
    );
    assert_eq!(call(Some(json!({"status":204}))), Ok((204, Value::Null)));
    for status in [json!(199), json!(600), json!("200"), Value::Null] {
        assert_eq!(call(Some(json!({"status":status}))), Err(INVALID_RESPONSE));
    }
    assert_eq!(call(None), Err(INTERNAL));
}

#[test]
fn cancellation_requires_an_explicit_active_request() {
    let cancelled = |reply| {
        Probe(c"request.cancelled", json!({}), reply)
            .host()
            .request()
            .cancelled()
    };
    assert!(cancelled(None));
    assert!(cancelled(Some(json!({}))));
    assert!(cancelled(Some(json!({"cancelled":"false"}))));
    assert!(cancelled(Some(json!({"cancelled":true}))));
    assert!(!cancelled(Some(json!({"cancelled":false}))));
}

#[test]
fn http_reader_validates_chunks_and_drains_the_final_block() {
    use std::io::Read;
    let request = crate::Request {
        upload: "stream".into(),
        ..Default::default()
    };
    let probe = |reply| Probe(c"stream.pull", Value::Null, Some(reply));
    for reply in [json!([]), json!([2]), json!([0])] {
        assert!(request
            .reader(probe(reply).host())
            .unwrap()
            .read_exact(&mut [0])
            .is_err());
    }
    let host = probe(json!([1, 1, 2]));
    let mut reader = request.reader(host.host()).unwrap();
    let mut byte = [0];
    for expected in [1, 2] {
        reader.read_exact(&mut byte).unwrap();
        assert_eq!(byte[0], expected);
    }
    assert_eq!(reader.read(&mut byte).unwrap(), 0);
    assert_eq!(request.bytes(host.host(), 1).unwrap_err().0, 413);
    assert_eq!(request.bytes(host.host(), 2).unwrap(), [1, 2]);
    assert!(request
        .bytes(probe(json!([1])).host(), 1)
        .unwrap()
        .is_empty());
    let inline = crate::Request {
        body: json!({"k":123}),
        ..Default::default()
    };
    assert_eq!(inline.json::<Value>(host.host()).unwrap(), inline.body);
}

#[test]
fn state_and_references_use_the_current_scope() {
    Probe(
        c"state.publish",
        json!({"name":"items","state":[1]}),
        Some(json!({})),
    )
    .host()
    .state()
    .publish("items", json!([1]))
    .unwrap();
    let get = |reply| {
        Probe(c"references.get", json!({}), Some(reply))
            .host()
            .references()
            .get()
    };
    assert_eq!(get(json!({"value":null})), Ok(Value::Null));
    assert_eq!(get(json!({})), Err(INTERNAL));
    Probe(c"references.set", json!({"value":null}), Some(json!({})))
        .host()
        .references()
        .set(Value::Null)
        .unwrap();
    let list = |reply| {
        Probe(c"references.list", json!({}), Some(reply))
            .host()
            .references()
            .list()
    };
    assert_eq!(list(json!({"values":[1,2]})), Ok(vec![json!(1), json!(2)]));
    assert_eq!(list(json!({"values":null})), Err(INTERNAL));
}

#[test]
fn string_callbacks_validate_their_fields() {
    let uuid = Probe(c"host.uuid", json!({}), Some(json!({"id":"token"})));
    assert_eq!(uuid.uuid().unwrap(), "token");
    let auth = Probe(c"auth.account", json!({}), Some(json!({"username":""})));
    assert_eq!(auth.host().auth().account().unwrap(), "");
    let seal = Probe(
        c"crypto.seal",
        json!({"value":"a"}),
        Some(json!({"value":"b"})),
    );
    assert_eq!(seal.host().crypto().seal("a").unwrap(), "b");
    let open = Probe(
        c"crypto.open",
        json!({"value":"b"}),
        Some(json!({"value":"a"})),
    );
    assert_eq!(open.host().crypto().open("b").unwrap(), "a");
    let invalid = Probe(
        c"crypto.open",
        json!({"value":"b"}),
        Some(json!({"value":null})),
    );
    assert_eq!(invalid.host().crypto().open("b"), Err(INTERNAL));
}
