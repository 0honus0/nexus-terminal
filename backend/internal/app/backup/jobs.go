package backup

import (
	"context"
	"time"

	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
)

const planChanged = "BACKUP_RESTORE_PLAN_CHANGED"

type restoreJob struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

type jobStatus struct {
	Job *restoreJob `json:"job"`
}

type preview struct {
	jobID    string
	revision string
	token    string
	digest   [32]byte
	expires  time.Time
}

func (s *Service) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.active)
	s.active = nil
}

func (s *Service) currentStatus() jobStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

func (s *Service) publishStatus() {
	s.app.State.Publish("backup.status", s.currentStatus())
}

func (s *Service) setJob(job restoreJob) {
	s.mu.Lock()
	s.current = jobStatus{Job: &job}
	s.mu.Unlock()
	s.publishStatus()
}

func (s *Service) apply(job restoreJob, values *archive) {
	defer s.finish()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.replace(ctx, values); err != nil {
		switch err {
		case registryapi.ErrInventoryChanged:
			job.Error = planChanged
		case errTrigger, errRelationship:
			job.Error = err.Error()
		}
		job.State = "failed"
		s.app.Log.Warn("BACKUP_RESTORE_FAILED")
	} else {
		job.State = "succeeded"
	}
	s.setJob(job)
}
