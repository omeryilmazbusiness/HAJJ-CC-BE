package http

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/omeryilmazbusiness/hajj-cc-be/internal/platform/httpx"
	"github.com/omeryilmazbusiness/hajj-cc-be/internal/work/domain"
)

type noteRequest struct {
	Note string `json:"note"`
}

type logResponse struct {
	ID         uuid.UUID  `json:"id"`
	UnitID     *uuid.UUID `json:"unit_id"`
	Action     string     `json:"action"`
	ActorID    uuid.UUID  `json:"actor_id"`
	ActorName  string     `json:"actor_name"`
	PersonID   *uuid.UUID `json:"person_id"`
	PersonName string     `json:"person_name"`
	Note       string     `json:"note"`
	CreatedAt  time.Time  `json:"created_at"`
}

func toLog(e *domain.LogEntry) logResponse {
	return logResponse{
		ID: e.ID, UnitID: optID(e.UnitID), Action: e.Action, ActorID: e.ActorID, ActorName: e.ActorName,
		PersonID: optID(e.PersonID), PersonName: e.PersonName, Note: e.Note, CreatedAt: e.At,
	}
}

func (h *Handler) listLog(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	rows, err := h.tasks.Log(r.Context(), id)
	if err != nil {
		return err
	}
	items := make([]logResponse, 0, len(rows))
	for _, e := range rows {
		items = append(items, toLog(e))
	}
	return writeList(w, items, uuid.Nil)
}

func (h *Handler) addComment(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	var req noteRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	e, err := h.tasks.Comment(r.Context(), id, req.Note)
	if err != nil {
		return err
	}
	return created(w, "/api/v1/tasks/"+id.String()+"/log", toLog(e))
}

func (h *Handler) startUnit(w http.ResponseWriter, r *http.Request) error {
	return h.moveUnit(w, r, h.tasks.StartUnit)
}

func (h *Handler) blockUnit(w http.ResponseWriter, r *http.Request) error {
	var req noteRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	return h.moveUnit(w, r, func(ctx context.Context, taskID, unitID uuid.UUID) (*domain.TaskUnit, error) {
		return h.tasks.BlockUnit(ctx, taskID, unitID, req.Note)
	})
}

func (h *Handler) returnUnit(w http.ResponseWriter, r *http.Request) error {
	var req noteRequest
	if err := httpx.DecodeJSON(w, r, &req); err != nil {
		return err
	}
	return h.moveUnit(w, r, func(ctx context.Context, taskID, unitID uuid.UUID) (*domain.TaskUnit, error) {
		return h.tasks.ReturnUnit(ctx, taskID, unitID, req.Note)
	})
}

func (h *Handler) moveUnit(w http.ResponseWriter, r *http.Request, move func(ctx context.Context, taskID, unitID uuid.UUID) (*domain.TaskUnit, error)) error {
	taskID, err := pathID(r, domain.ErrTaskNotFound)
	if err != nil {
		return err
	}
	unitID, err := unitPathID(r)
	if err != nil {
		return err
	}
	unit, err := move(r.Context(), taskID, unitID)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, toUnit(unit))
}
