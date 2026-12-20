package nexus

import (
	"crypto/rand"
	"encoding/json"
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

func (b *backend) reply(method string, resp Response) []byte {
	if resp.Pending != nil {
		if method != "http.handle" && method != "rpc.handle" || resp.Status != 0 || resp.Body != nil || resp.Stream != nil || resp.Forward != nil || resp.Headers != nil || resp.Authenticated || resp.ChallengeID != "" {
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
	if !ready {
		return waitReply(id)
	}
	delete(b.pending, id)
	defer call.work.Close()
	if resp.Pending != nil {
		// The host only accepts the original ticket. A second yield must
		// return false from Poll instead of returning a new pending request.
		resp.closeSources()
		return nil
	}
	return b.reply(call.method, resp)
}
