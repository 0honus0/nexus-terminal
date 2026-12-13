package settings

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"
)

func TestRestoreAndPatchPublication(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	publishing := make(chan struct{})
	release := make(chan struct{})
	var events []int64
	s, _ := host(t, func(_ string, _ string, value any) {
		revision := value.(snapshot).Revision
		if revision == 1 {
			close(publishing)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		events = append(events, revision)
	})

	values := maps.Clone(defaults)
	values["theme"] = "dark"
	restored := make(chan error, 1)
	go func() {
		restored <- s.Restore(ctx, values, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "CREATE TABLE related_data(id TEXT)")
			return err
		})
	}()
	select {
	case <-publishing:
	case err := <-restored:
		t.Fatalf("restore returned before publishing: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	// The transaction has committed, but the next writer must not publish
	// until this revision has reached all subscribers.
	var n int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM related_data").Scan(&n); err != nil {
		t.Fatal(err)
	}
	current, err := s.read(ctx)
	if err != nil || current.Revision != 1 || !maps.Equal(current.Preferences, values) {
		t.Fatalf("restored settings not visible during publication: %+v %v", current, err)
	}
	if s.write.TryLock() {
		s.write.Unlock()
		t.Fatal("write lock released before publication completed")
	}
	patch := make(chan error, 1)
	go func() {
		_, err := s.update(ctx, patchSettings, map[string]any{"locale": "zh"})
		patch <- err
	}()
	close(release)
	if err := <-restored; err != nil {
		t.Fatal(err)
	}
	if err := <-patch; err != nil {
		t.Fatal(err)
	}
	current, err = s.read(ctx)
	if err != nil || current.Preferences["theme"] != "dark" || current.Preferences["locale"] != "zh" ||
		!slices.Equal(events, []int64{0, 1, 2}) {
		t.Fatalf("settings=%+v revisions=%v err=%v", current, events, err)
	}
}

func TestRestoreRollsBackRelatedWrites(t *testing.T) {
	var events int
	s, _ := host(t, func(string, string, any) { events++ })
	ctx := t.Context()
	if err := s.Restore(ctx, map[string]any{"locale": "en"}, func(*sql.Tx) error {
		t.Fatal("incomplete settings reached the write transaction")
		return nil
	}); err != errInvalid {
		t.Fatalf("accepted partial settings: %v", err)
	}
	// A late failure of the settings update rolls back preceding writes.
	err := s.Restore(ctx, defaults, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM preferences WHERE id='owner'")
		return err
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected missing owner, got %v", err)
	}
	current, err := s.read(ctx)
	if err != nil || current.Revision != 0 || !maps.Equal(current.Preferences, defaults) || events != 1 {
		t.Fatalf("rollback left settings=%+v events=%d err=%v", current, events, err)
	}
}
