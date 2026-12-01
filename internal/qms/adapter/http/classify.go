package http

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/qms/app"
)

type classifyRequest struct {
	Category string `json:"category"`
	Severity string `json:"severity"`
	Note     string `json:"note"`
}

// classify records a person's category and severity for one issue.
func (h *Handler) classify(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	var req classifyRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	issue, err := h.issues.Classify(r.Context(), id, app.ClassifyCommand{
		Category: req.Category, Severity: req.Severity, Note: req.Note,
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, mapIssue(issue))
}

type classificationResponse struct {
	ID        uuid.UUID  `json:"id"`
	Source    string     `json:"source"`
	Category  string     `json:"category"`
	Severity  string     `json:"severity"`
	Note      string     `json:"note"`
	ActorID   *uuid.UUID `json:"actor_id"`
	CreatedAt time.Time  `json:"created_at"`
}

// classifications lists every classification of one issue, oldest first.
func (h *Handler) classifications(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r)
	if err != nil {
		return err
	}
	rows, err := h.issues.ClassificationHistory(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]classificationResponse, 0, len(rows))
	for _, rec := range rows {
		items = append(items, classificationResponse{
			ID: rec.ID, Source: rec.Source, Category: rec.Category, Severity: rec.Severity,
			Note:    rec.Note,
			ActorID: ptr(rec.ActorID), CreatedAt: rec.CreatedAt,
		})
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"items": items})
}
