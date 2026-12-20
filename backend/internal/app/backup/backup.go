// Package backup owns encrypted archives, preview tokens and restore jobs.
package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/0honus0/nexus-terminal/backend/internal/app/marketplace"
	"github.com/0honus0/nexus-terminal/backend/internal/app/settings"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/storage"
	"github.com/0honus0/nexus-terminal/backend/internal/platform/web"
	"github.com/google/uuid"
)

const (
	PluginID    = "@nexus-terminal/backup"
	planChanged = "BACKUP_RESTORE_PLAN_CHANGED"
	backupPath  = "/api/plugins/%40nexus-terminal%2Fbackup"
)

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

type Service struct {
	DB       *sql.DB
	Settings *settings.Service
	Market   *marketplace.Service
	Storage  *storage.Service
	Publish  func(pluginID, name string, value any)

	mu      sync.Mutex
	closed  bool
	active  chan struct{}
	current jobStatus

	// Only the operation holding the active slot accesses previews.
	previews []preview
}

type exportRequest struct {
	Password string `json:"password"`
}

type importRequest struct {
	Password string     `json:"password"`
	File     backupFile `json:"file"`
}

type restoreRequest struct {
	importRequest
	Token string `json:"token"`
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST "+backupPath+"/export", s.export)
	mux.HandleFunc("POST "+backupPath+"/preview", s.preview)
	mux.HandleFunc("POST "+backupPath+"/restore", s.restore)
	mux.HandleFunc("GET "+backupPath+"/status", s.status)
	s.Publish(PluginID, "backup.status", s.current)
}

// At most one archive may be resident or deriving a password key at a time.
func (s *Service) begin(w http.ResponseWriter) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		web.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
		return false
	}
	if s.active != nil {
		s.mu.Unlock()
		web.Fail(w, http.StatusConflict, "BACKUP_BUSY")
		return false
	}
	s.active = make(chan struct{})
	s.mu.Unlock()
	return true
}

func (s *Service) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.active)
	s.active = nil
}

// Close drains a restore already accepted by the host before SQLite is released.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	done := s.active
	s.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	status := s.current
	s.mu.Unlock()
	web.JSON(w, status)
}

func (s *Service) setJob(job restoreJob) {
	status := jobStatus{Job: &job}
	s.mu.Lock()
	s.current = status
	s.mu.Unlock()
	s.Publish(PluginID, "backup.status", status)
}

// Zod checks JavaScript string lengths in UTF-16 code units.
func stringLength(s string) int {
	var n int
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func validPassword(password string) bool {
	return password != "" && stringLength(password) <= 1024
}

func (s *Service) export(w http.ResponseWriter, r *http.Request) {
	if !s.begin(w) {
		return
	}
	defer s.finish()
	var req exportRequest
	if !web.Decode(w, r, &req) {
		return
	}
	if !validPassword(req.Password) {
		web.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	current, err := s.capture(r.Context())
	if err != nil {
		archiveFailure(w, err, "BACKUP_EXPORT_FAILED")
		return
	}
	file, err := encodeArchive(current, req.Password)
	if err != nil {
		archiveFailure(w, err, "BACKUP_EXPORT_FAILED")
		return
	}
	web.JSON(w, file)
}

func (req importRequest) valid() bool {
	return validPassword(req.Password) && req.File.Format == 1 && req.File.Payload != "" &&
		len(req.File.Payload) <= payloadLimit && !strings.ContainsAny(req.File.Payload, "\r\n")
}

func archiveFailure(w http.ResponseWriter, err error, fallback string) {
	switch err {
	case errInvalid, errDecrypt:
		web.Fail(w, http.StatusBadRequest, err.Error())
	case errTooLarge:
		web.Fail(w, http.StatusRequestEntityTooLarge, err.Error())
	case marketplace.ErrInventoryChanged:
		web.Fail(w, http.StatusConflict, planChanged)
	case errMismatch, errDependency, errVersion, errRelationship, errTrigger:
		web.Fail(w, http.StatusConflict, err.Error())
	default:
		web.Fail(w, http.StatusInternalServerError, fallback)
	}
}

func (s *Service) open(w http.ResponseWriter, r *http.Request, req importRequest, expected string) *archive {
	contents, err := decodeArchive(req.File, req.Password)
	if err == nil {
		inventory := s.inventory()
		if expected != "" && expected != inventory.Revision {
			err = marketplace.ErrInventoryChanged
		} else {
			var requirements []targetRequirement
			requirements, err = contents.checkTarget(inventory)
			if len(requirements) > 0 {
				web.FailWithDetails(w, http.StatusConflict, err.Error(), requirements)
				return nil
			}
		}
	}
	if err == nil {
		tx, e := s.DB.BeginTx(r.Context(), nil)
		if e != nil {
			err = e
		} else {
			err = contents.checkDatabase(r.Context(), tx)
			tx.Rollback()
		}
	}
	if err != nil {
		archiveFailure(w, err, "BACKUP_RESTORE_FAILED")
		return nil
	}
	return contents
}

func (s *Service) preview(w http.ResponseWriter, r *http.Request) {
	if !s.begin(w) {
		return
	}
	defer s.finish()
	var req importRequest
	if !web.DecodeLimit(w, r, &req, requestLimit) {
		return
	}
	if !req.valid() {
		web.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	contents := s.open(w, r, req, "")
	if contents == nil || r.Context().Err() != nil {
		return
	}
	plan := preview{
		jobID:    uuid.NewString(),
		revision: contents.revision,
		token:    uuid.NewString(),
		digest:   sha256.Sum256([]byte(req.File.Payload)),
		expires:  time.Now().Add(5 * time.Minute),
	}
	if len(s.previews) == 32 {
		s.previews = s.previews[1:]
	}
	s.previews = append(s.previews, plan)
	tables := make([]map[string]any, 0, len(contents.Entries))
	for _, e := range contents.Entries {
		tables = append(tables, map[string]any{"pluginId": e.PluginID, "table": e.Table.Table, "rows": len(e.Rows)})
	}
	web.JSON(w, map[string]any{
		"jobId":  plan.jobID,
		"token":  plan.token,
		"tables": tables,
	})
}

func (s *Service) restore(w http.ResponseWriter, r *http.Request) {
	if !s.begin(w) {
		return
	}
	accepted := false
	defer func() {
		if !accepted {
			s.finish()
		}
	}()
	var req restoreRequest
	if !web.DecodeLimit(w, r, &req, requestLimit) {
		return
	}
	if !req.valid() || len(req.Token) != 36 || uuid.Validate(req.Token) != nil {
		web.Fail(w, http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	digest := sha256.Sum256([]byte(req.File.Payload))
	index := slices.IndexFunc(s.previews, func(p preview) bool {
		return p.token == req.Token && p.digest == digest && time.Now().Before(p.expires)
	})
	if index < 0 {
		web.Fail(w, http.StatusConflict, "BACKUP_PREVIEW_EXPIRED")
		return
	}
	values := s.open(w, r, req.importRequest, s.previews[index].revision)
	if values == nil || r.Context().Err() != nil {
		return
	}
	if !time.Now().Before(s.previews[index].expires) {
		web.Fail(w, http.StatusConflict, "BACKUP_PREVIEW_EXPIRED")
		return
	}
	job := restoreJob{ID: s.previews[index].jobID, State: "restoring"}
	s.previews = nil
	s.setJob(job)
	accepted = true
	go s.apply(job, values)
	web.JSONStatus(w, http.StatusAccepted, job)
}

func (s *Service) apply(job restoreJob, values *archive) {
	defer s.finish()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.replace(ctx, values); err != nil {
		switch err {
		case marketplace.ErrInventoryChanged:
			job.Error = planChanged
		case errTrigger, errRelationship:
			job.Error = err.Error()
		}
		job.State = "failed"
		slog.Warn("BACKUP_RESTORE_FAILED")
	} else {
		job.State = "succeeded"
	}
	s.setJob(job)
}
