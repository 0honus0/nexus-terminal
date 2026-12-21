package backend

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type startupStep struct {
	name    string
	log     *[]string
	failure error
}

func (s startupStep) Init(context.Context) error {
	*s.log = append(*s.log, "start "+s.name)
	return s.failure
}

func (s startupStep) Close() {
	*s.log = append(*s.log, "close "+s.name)
}

func TestStartupFailureClosesOnlyInitializedServices(t *testing.T) {
	var app application
	var log []string
	failure := errors.New("startup failed")

	app.life.OnStart("subscription", func(context.Context) error { return nil }, func() { log = append(log, "unsubscribe") })
	for _, s := range []startupStep{{"one", &log, nil}, {"two", &log, nil}, {"broken", &log, failure}, {"late", &log, nil}} {
		app.life.OnStart(s.name, s.Init, s.Close)
	}
	err := app.life.Start(t.Context())
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	app.life.Close()
	app.life.Close()
	if !slices.Equal(log, []string{"start one", "start two", "start broken", "close two", "close one", "unsubscribe"}) {
		t.Fatalf("startup sequence: %v", log)
	}
}
