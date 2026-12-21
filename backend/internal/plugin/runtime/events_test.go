package runtime

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/runtime/api"
)

type testObserver struct {
	entered chan struct{}
	release chan struct{}
}

func (o *testObserver) ReadinessChanged(context.Context) { panic("unexpected readiness change") }

func (o *testObserver) CleanupChanged() {
	close(o.entered)
	<-o.release
}

func TestUnsubscribeDrainsCallbacks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s Service
		o := &testObserver{entered: make(chan struct{}), release: make(chan struct{})}
		remove := s.Subscribe(runtimeapi.Observer{CleanupChanged: o.CleanupChanged})
		go s.publishCleanup()
		<-o.entered
		done := make(chan struct{})
		go func() { remove(); close(done) }()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("detached while a callback was running")
		default:
		}
		s.publishCleanup()
		close(o.release)
		<-done
		remove()
		s.publishCleanup()
	})
}
