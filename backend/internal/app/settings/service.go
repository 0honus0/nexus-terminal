package settings

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"reflect"
)

// An edit is applied again to the latest snapshot on a revision conflict.
// Returning nil leaves the revision and the subscription feed untouched.
type edit func(snapshot) (map[string]any, error)

func initializeLocale(locale string) edit {
	return func(current snapshot) (map[string]any, error) {
		if current.Revision != 0 {
			return nil, nil
		}
		next := maps.Clone(current.Preferences)
		next["locale"] = locale
		return next, nil
	}
}

func patchSettings(values map[string]any) edit {
	return func(current snapshot) (map[string]any, error) {
		if len(values) == 0 {
			return nil, nil
		}
		next := maps.Clone(current.Preferences)
		maps.Copy(next, values)
		return next, nil
	}
}

func changePins(keys []any, pinned bool) edit {
	return func(current snapshot) (map[string]any, error) {
		next := maps.Clone(current.Preferences)
		if err := applyPins(next, keys, pinned); err != nil {
			return nil, err
		}
		return next, nil
	}
}

func (s *Service) update(ctx context.Context, apply edit) (snapshot, error) {
	s.write.Lock()
	defer s.write.Unlock()
	for {
		current, err := s.read(ctx)
		if err != nil {
			return snapshot{}, err
		}
		next, err := apply(current)
		if err != nil {
			return snapshot{}, err
		}
		// Even an unchanged locale must claim revision zero on first login.
		if next == nil || current.Revision != 0 && reflect.DeepEqual(next, current.Preferences) {
			return current, nil
		}
		revision, err := s.savePreferences(ctx, current.Revision, next)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return snapshot{}, err
		}
		saved := snapshot{Preferences: next, Revision: revision}
		s.publish(saved)
		return saved, nil
	}
}
