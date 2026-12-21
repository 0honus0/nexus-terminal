// Package login defines the contract shared by account and plugin registration.
package login

import (
	"context"
	"regexp"
)

// Spec is the public declaration. The registry binds identity and
// callbacks to the activated instance, never to caller-supplied metadata.
type Spec struct {
	ID       string `json:"id"`
	Start    string `json:"start"`
	Finish   string `json:"finish"`
	Redirect bool   `json:"redirect"`
}

var loginSegment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (m Spec) Valid() bool {
	return m.ID != "password" && m.Start != m.Finish && loginSegment.MatchString(m.ID) && loginSegment.MatchString(m.Start) && loginSegment.MatchString(m.Finish)
}

type Provider interface {
	ReadyAt(context.Context, string) bool
	LastReady(string) bool
	Login(context.Context, []byte) ([]byte, error)
}

type Method struct {
	Spec
	PluginID, Revision string
	Provider           Provider
}

// Candidate binds a loaded instance to the visibility of its dependencies.
type Candidate struct {
	Method
	PublicDependencies bool
}

// Resolve rejects ambiguous redirects even if one provider cannot currently
// expose its dependencies. Changing visibility must not retarget a login.
func Resolve(candidates []Candidate) []Method {
	counts := map[string]int{}
	for _, c := range candidates {
		counts[c.ID]++
	}
	var methods []Method
	for _, c := range candidates {
		if c.PublicDependencies && counts[c.ID] == 1 && c.Spec.Valid() && c.Provider != nil {
			methods = append(methods, c.Method)
		}
	}
	return methods
}
