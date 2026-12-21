package nexus

import (
	"crypto/rand"
	"encoding/json"
	"reflect"
)

// PendingRequest lets an HTTP or RPC handler yield its native call slot until
// work finishes. Poll must not block or retain Storage. Return (Response{}, false)
// while busy. Close must stop and join any worker and release its owned input.
// It runs once, including after successful completion.
type PendingRequest interface {
	Poll(Storage) (Response, bool)
	Close()
}

type pendingCall struct {
	work   PendingRequest
	method string
}

func (resp Response) hasResult() bool {
	return resp.Status != 0 || resp.Body != nil || resp.Stream != nil || resp.Forward != nil ||
		resp.Headers != nil || resp.Authenticated || resp.ChallengeID != ""
}

func (b *backend) reply(method string, resp Response) []byte {
	if resp.Pending != nil {
		if method != "http.handle" && method != "rpc.handle" || resp.hasResult() {
			resp.Pending.Close()
			resp.closeSources()
			return nil
		}
		if b.pending == nil {
			b.pending = make(map[string]pendingCall)
		}
		id := rand.Text()
		b.pending[id] = pendingCall{work: resp.Pending, method: method}
		return waitReply(id)
	}
	if resp.Stream != nil || resp.Forward != nil {
		if method != "http.handle" || resp.Status < 200 || resp.Status >= 300 || resp.Status == 204 || resp.Status == 205 || resp.Body != nil || resp.Stream != nil && resp.Forward != nil {
			resp.closeSources()
			return nil
		}
		return b.responseBody(resp)
	}
	raw, _ := json.Marshal(resp)
	return raw
}

func waitReply(id string) []byte {
	raw, _ := json.Marshal(map[string]string{"wait": id})
	return raw
}

func (b *backend) resume(host Storage, id string, cancel bool) []byte {
	call, ok := b.pending[id]
	if cancel {
		if ok {
			delete(b.pending, id)
			call.work.Close()
		}
		return []byte(`{}`)
	}
	if !ok {
		return nil
	}
	resp, ready := call.work.Poll(host)
	if !ready && resp.Pending == nil && !resp.hasResult() {
		return waitReply(id)
	}
	delete(b.pending, id)
	defer call.work.Close()
	if ready && resp.Pending == nil {
		return b.reply(call.method, resp)
	}
	// An unfinished poll must be empty. Neither outcome may transfer a
	// second ticket. Release discarded resources without closing the
	// original worker twice when the caller returns it again.
	if next := resp.Pending; next != nil && (!reflect.ValueOf(next).Comparable() || next != call.work) {
		next.Close()
	}
	resp.closeSources()
	return nil
}
