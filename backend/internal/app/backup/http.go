package backup

import (
	"crypto/sha256"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/0honus0/nexus-terminal/backend/internal/infra/httpserver/api"
	"github.com/0honus0/nexus-terminal/backend/internal/plugin/registry/api"
	"github.com/google/uuid"
)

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

func (s *Service) registerHTTP(routes httpapi.Routes) {
	routes.POST("/export", s.export)
	routes.POST("/preview", s.preview)
	routes.POST("/restore", s.restore)
	routes.GET("/status", s.status)
}

// At most one archive may be resident or deriving a password key at a time.
func (s *Service) begin(c httpapi.Request) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		c.Fail(http.StatusServiceUnavailable, "HTTP_ROUTE_CLOSED")
		return false
	}
	if s.active != nil {
		s.mu.Unlock()
		c.Fail(http.StatusConflict, "BACKUP_BUSY")
		return false
	}
	s.active = make(chan struct{})
	s.mu.Unlock()
	return true
}

func (s *Service) status(c httpapi.Request) {
	c.JSON(s.currentStatus())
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

func (s *Service) export(c httpapi.Request) {
	if !s.begin(c) {
		return
	}
	defer s.finish()
	var req exportRequest
	if !c.Decode(&req) {
		return
	}
	if !validPassword(req.Password) {
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	current, err := s.capture(c.Context())
	if err != nil {
		archiveFailure(c, err, "BACKUP_EXPORT_FAILED")
		return
	}
	file, err := encodeArchive(current, req.Password)
	if err != nil {
		archiveFailure(c, err, "BACKUP_EXPORT_FAILED")
		return
	}
	c.JSON(file)
}

func (req importRequest) valid() bool {
	return validPassword(req.Password) && req.File.Format == 1 && req.File.Payload != "" &&
		len(req.File.Payload) <= payloadLimit && !strings.ContainsAny(req.File.Payload, "\r\n")
}

func archiveFailure(c httpapi.Request, err error, fallback string) {
	switch err {
	case errInvalid, errDecrypt:
		c.Fail(http.StatusBadRequest, err.Error())
	case errTooLarge:
		c.Fail(http.StatusRequestEntityTooLarge, err.Error())
	case registryapi.ErrInventoryChanged:
		c.Fail(http.StatusConflict, planChanged)
	case errMismatch, errDependency, errVersion, errRelationship, errTrigger:
		c.Fail(http.StatusConflict, err.Error())
	default:
		c.Fail(http.StatusInternalServerError, fallback)
	}
}

func (s *Service) open(c httpapi.Request, req importRequest, expected string) *archive {
	contents, err := s.decodeArchive(req.File, req.Password)
	if err == nil {
		inventory := s.app.Host.Plugins.Inventory()
		if expected != "" && expected != inventory.Revision {
			err = registryapi.ErrInventoryChanged
		} else {
			var requirements []targetRequirement
			requirements, err = contents.checkTarget(inventory)
			if len(requirements) > 0 {
				c.FailWithDetails(http.StatusConflict, err.Error(), requirements)
				return nil
			}
		}
	}
	if err == nil {
		tx, e := s.app.Host.DB.SQL().BeginTx(c.Context(), nil)
		if e != nil {
			err = e
		} else {
			err = s.checkDatabase(c.Context(), tx, contents)
			tx.Rollback()
		}
	}
	if err != nil {
		archiveFailure(c, err, "BACKUP_RESTORE_FAILED")
		return nil
	}
	return contents
}

func (s *Service) preview(c httpapi.Request) {
	if !s.begin(c) {
		return
	}
	defer s.finish()
	var req importRequest
	if !c.DecodeLimit(&req, requestLimit) {
		return
	}
	if !req.valid() {
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	contents := s.open(c, req, "")
	if contents == nil || c.Context().Err() != nil {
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
	c.JSON(map[string]any{
		"jobId":  plan.jobID,
		"token":  plan.token,
		"tables": tables,
	})
}

func (s *Service) restore(c httpapi.Request) {
	if !s.begin(c) {
		return
	}
	accepted := false
	defer func() {
		if !accepted {
			s.finish()
		}
	}()
	var req restoreRequest
	if !c.DecodeLimit(&req, requestLimit) {
		return
	}
	if !req.valid() || len(req.Token) != 36 || uuid.Validate(req.Token) != nil {
		c.Fail(http.StatusBadRequest, "HTTP_INVALID_REQUEST")
		return
	}
	digest := sha256.Sum256([]byte(req.File.Payload))
	index := slices.IndexFunc(s.previews, func(p preview) bool {
		return p.token == req.Token && p.digest == digest && time.Now().Before(p.expires)
	})
	if index < 0 {
		c.Fail(http.StatusConflict, "BACKUP_PREVIEW_EXPIRED")
		return
	}
	values := s.open(c, req.importRequest, s.previews[index].revision)
	if values == nil || c.Context().Err() != nil {
		return
	}
	if !time.Now().Before(s.previews[index].expires) {
		c.Fail(http.StatusConflict, "BACKUP_PREVIEW_EXPIRED")
		return
	}
	job := restoreJob{ID: s.previews[index].jobID, State: "restoring"}
	s.previews = nil
	s.setJob(job)
	accepted = true
	go s.apply(job, values)
	c.JSONStatus(http.StatusAccepted, job)
}
