package nexus

import (
	"encoding/json"
	"slices"
	"testing"
)

type pendingFixture struct {
	polls, closes int
	first         Storage
}

func (f *pendingFixture) Poll(s Storage) (Response, bool) {
	if f.first == s {
		panic("reused caller scope")
	}
	f.polls++
	if f.polls == 1 {
		return Response{}, false
	}
	return Response{Status: 200, Body: "ok"}, true
}

func (f *pendingFixture) Close() { f.closes++ }

func TestPendingCallsReleaseTheirOwnWork(t *testing.T) {
	var jobs []*pendingFixture
	start := func(s Storage) Response {
		f := &pendingFixture{first: s}
		jobs = append(jobs, f)
		return Response{Pending: f}
	}
	b := backend{
		handle: func(s Storage, _ Request) Response { return start(s) },
		rpc:    func(s Storage, _ string, _ map[string]any) Response { return start(s) },
	}
	var registration struct{ Methods []string }
	if err := json.Unmarshal(b.dispatch("plugin.register", nil), &registration); err != nil || !slices.Contains(registration.Methods, "request.resume") {
		t.Fatal(registration, err)
	}
	begin := func(method, input string) string {
		t.Helper()
		var ticket struct{ Wait string }
		if err := json.Unmarshal(b.dispatch(method, []byte(input)), &ticket); err != nil || ticket.Wait == "" {
			t.Fatal(err, ticket)
		}
		return ticket.Wait
	}
	http := begin("http.handle", `{"method":"POST","path":"/"}`)
	rpc := begin("rpc.handle", `{"method":"write"}`)
	if rpc == http || len(b.pending) != 2 {
		t.Fatal("crossed tickets")
	}
	if _, err := jobs[0].first.Get("x"); err == nil {
		t.Fatal("scope retained")
	}
	in := `{"id":"` + http + `"}`
	if begin("request.resume", in) != http {
		t.Fatal("changed ticket")
	}
	for range 2 {
		if got := string(b.dispatch("request.resume", []byte(`{"id":"`+rpc+`","cancel":true}`))); got != "{}" {
			t.Fatal(got)
		}
	}
	if jobs[1].polls != 0 || jobs[1].closes != 1 || jobs[0].closes != 0 {
		t.Fatal("wrong cancellation")
	}
	if got := string(b.dispatch("request.resume", []byte(in))); got != `{"status":200,"body":"ok"}` {
		t.Fatal(got)
	}
	if jobs[0].closes != 1 || len(b.pending) != 0 || b.dispatch("request.resume", []byte(in)) != nil {
		t.Fatal("completion not released")
	}
	begin("rpc.handle", `{"method":"write"}`)
	b.dispatch("plugin.stop", nil)
	if jobs[2].closes != 1 || len(b.pending) != 0 {
		t.Fatal("pending call survived stop")
	}
}

func TestPendingResponseIsExclusive(t *testing.T) {
	f := &pendingFixture{}
	var b backend
	if b.reply("http.handle", Response{Status: 200, Pending: f}) != nil || f.closes != 1 {
		t.Fatal("mixed pending and ordinary response")
	}
	if b.reply("login.handle", Response{Pending: f}) != nil || f.closes != 2 {
		t.Fatal("pending login accepted")
	}
}
