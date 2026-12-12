package preferences

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/0honus0/nexus-terminal/internal/market"
	"github.com/0honus0/nexus-terminal/internal/web"
	"github.com/google/uuid"
)

const (
	backupID   = "@nexus-terminal/backup"
	backupPath = "/api/plugins/%40nexus-terminal%2Fbackup"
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
	revision string
	token    string
	digest   [32]byte
	expires  time.Time
}

type backups struct {
	mu     sync.Mutex
	closed bool
	active chan struct{}
	status jobStatus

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

// At most one archive may be resident or deriving a password key at a time.
func (b *backups) begin(w http.ResponseWriter) bool {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		web.Fail(w, http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
		return false
	}
	if b.active != nil {
		b.mu.Unlock()
		web.Fail(w, http.StatusConflict, "BACKUP_BUSY")
		return false
	}
	b.active = make(chan struct{})
	b.mu.Unlock()
	return true
}

func (b *backups) finish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.active)
	b.active = nil
}

// Close drains a restore already accepted by the host before SQLite is released.
func (s *Service) Close() {
	s.backup.mu.Lock()
	s.backup.closed = true
	done := s.backup.active
	s.backup.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Service) status(w http.ResponseWriter, r *http.Request) {
	s.backup.mu.Lock()
	status := s.backup.status
	s.backup.mu.Unlock()
	web.JSON(w, status)
}

func (s *Service) setJob(job restoreJob) {
	status := jobStatus{Job: &job}
	s.backup.mu.Lock()
	s.backup.status = status
	s.backup.mu.Unlock()
	s.Publish(backupID, "backup.status", status)
}

func validPassword(password string) bool {
	return password != "" && stringLength(password) <= 1024
}

func (s *Service) export(w http.ResponseWriter, r *http.Request) {
	if !s.backup.begin(w) {
		return
	}
	defer s.backup.finish()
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
	case errMismatch, errDependency, errVersion, market.ErrInventoryChanged, errRelationship, errTrigger:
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
			err = market.ErrInventoryChanged
		} else {
			err = contents.checkTarget(inventory)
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
	if !s.backup.begin(w) {
		return
	}
	defer s.backup.finish()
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
		revision: contents.revision,
		token:    uuid.NewString(),
		digest:   sha256.Sum256([]byte(req.File.Payload)),
		expires:  time.Now().Add(5 * time.Minute),
	}
	if len(s.backup.previews) == 32 {
		s.backup.previews = s.backup.previews[1:]
	}
	s.backup.previews = append(s.backup.previews, plan)
	tables := make([]map[string]any, 0, len(contents.Entries))
	for _, e := range contents.Entries {
		tables = append(tables, map[string]any{"pluginId": e.PluginID, "table": e.Table.Table, "rows": len(e.Rows)})
	}
	web.JSON(w, map[string]any{
		"token": plan.token, "installs": []any{},
		"tables": tables,
	})
}

func (s *Service) restore(w http.ResponseWriter, r *http.Request) {
	if !s.backup.begin(w) {
		return
	}
	accepted := false
	defer func() {
		if !accepted {
			s.backup.finish()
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
	index := slices.IndexFunc(s.backup.previews, func(p preview) bool {
		return p.token == req.Token && p.digest == digest && time.Now().Before(p.expires)
	})
	if index < 0 {
		web.Fail(w, http.StatusConflict, "BACKUP_PREVIEW_EXPIRED")
		return
	}
	values := s.open(w, r, req.importRequest, s.backup.previews[index].revision)
	if values == nil || r.Context().Err() != nil {
		return
	}
	if !time.Now().Before(s.backup.previews[index].expires) {
		web.Fail(w, http.StatusConflict, "BACKUP_PREVIEW_EXPIRED")
		return
	}
	s.backup.previews = nil
	job := restoreJob{ID: uuid.NewString(), State: "restoring"}
	s.setJob(job)
	accepted = true
	go s.apply(job, values)
	web.JSONStatus(w, http.StatusAccepted, job)
}

func (s *Service) apply(job restoreJob, values *archive) {
	defer s.backup.finish()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.replace(ctx, values); err != nil {
		switch err {
		case market.ErrInventoryChanged, errTrigger, errRelationship:
			job.Error = err.Error()
		}
		job.State = "failed"
		slog.Warn("BACKUP_RESTORE_FAILED")
	} else {
		job.State = "succeeded"
	}
	s.setJob(job)
}
