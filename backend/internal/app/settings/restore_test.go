package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/sqlite/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/store/api"
)

func restoreValue(t *testing.T, values map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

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
	value := restoreValue(t, values)
	restored := make(chan error, 1)
	go func() {
		restored <- s.WithRestore(ctx, value, func(write storeapi.WriteRestore) error {
			tx, err := s.app.Host.DB.SQL().BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(ctx, "CREATE TABLE related_data(id TEXT)"); err != nil {
				return err
			}
			if err := write(tx); err != nil {
				return err
			}
			return tx.Commit()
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
	if err := s.app.Host.DB.SQL().QueryRowContext(ctx, "SELECT COUNT(*) FROM related_data").Scan(&n); err != nil {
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
		_, err := s.update(ctx, patchSettings(map[string]any{"locale": "zh"}))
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
	if err := s.WithRestore(ctx, restoreValue(t, map[string]any{"locale": "en"}), func(storeapi.WriteRestore) error {
		t.Fatal("incomplete settings reached the write transaction")
		return nil
	}); err != errInvalid {
		t.Fatalf("accepted partial settings: %v", err)
	}
	// A late failure of the settings update rolls back preceding writes.
	err := s.WithRestore(ctx, restoreValue(t, defaults), func(write storeapi.WriteRestore) error {
		tx, err := s.app.Host.DB.SQL().BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, "DELETE FROM preferences WHERE id='owner'"); err != nil {
			return err
		}
		return write(tx)
	})
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected missing owner, got %v", err)
	}
	current, err := s.read(ctx)
	if err != nil || current.Revision != 0 || !maps.Equal(current.Preferences, defaults) || events != 1 {
		t.Fatalf("rollback left settings=%+v events=%d err=%v", current, events, err)
	}
}

func TestRestoreWithoutCommitDoesNotPublish(t *testing.T) {
	var events int
	s, _ := host(t, func(string, string, any) { events++ })
	ctx := t.Context()
	value := restoreValue(t, defaults)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.WithRestore(canceled, value, func(storeapi.WriteRestore) error {
		t.Fatal("canceled restore opened a transaction")
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled restore returned %v", err)
	}
	if err := s.WithRestore(ctx, value, func(storeapi.WriteRestore) error { return nil }); err != errInvalid {
		t.Fatalf("omitted write returned %v", err)
	}
	aborted := errors.New("commit aborted")
	err := s.WithRestore(ctx, value, func(write storeapi.WriteRestore) error {
		tx, err := s.app.Host.DB.SQL().BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := write(tx); err != nil {
			return err
		}
		if err := write(tx); err != errInvalid {
			t.Fatal("applied preferences twice")
		}
		return aborted
	})
	if !errors.Is(err, aborted) {
		t.Fatal(err)
	}
	saved, err := s.read(ctx)
	if err != nil || saved.Revision != 0 || events != 1 {
		t.Fatalf("revision=%d events=%d err=%v", saved.Revision, events, err)
	}
}

func TestRestoreTableGuards(t *testing.T) {
	s, _ := host(t, func(string, string, any) {})
	for _, test := range []struct {
		ddl  string
		want error
	}{
		{"CREATE TRIGGER unexpected AFTER UPDATE ON preferences BEGIN SELECT 1; END", sqliteapi.ErrTrigger},
		{"CREATE TABLE unexpected(link REFERENCES PREFERENCES(id))", sqliteapi.ErrForeignKey},
	} {
		func() {
			tx, err := s.app.Host.DB.SQL().BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(t.Context(), test.ddl); err != nil {
				t.Fatal(err)
			}
			if err := s.CheckRestore(t.Context(), tx); err != test.want {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		}()
	}
}
