package handler

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gym-pulse/gym-pulse-api/internal/middleware"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/service"
)

// PrepHandler serves an athlete's prep list and prep drafts under
// /api/v1/nutrition. See docs/CONTRACTS.md "Meal prep".
type PrepHandler struct {
	svc    service.PrepService
	drafts service.PrepDraftService
	// draftTimeout is the provider deadline for one draft; the response
	// write deadline is extended past it for that route only.
	draftTimeout time.Duration
}

func NewPrepHandler(svc service.PrepService) *PrepHandler {
	return &PrepHandler{svc: svc}
}

// WithDrafts gives the handler the service behind the draft routes and the
// provider deadline one draft may take.
func (h *PrepHandler) WithDrafts(drafts service.PrepDraftService, timeout time.Duration) *PrepHandler {
	h.drafts, h.draftTimeout = drafts, timeout
	return h
}

// List godoc
// @Summary     The athlete's prep list: batches to cook, ready, and finished, and what to buy
// @Description Item values and totals describe one portion at each food's current facts; a batch stores none. The shopping list sums the batches still to cook.
// @Tags        nutrition
// @Success     200 {object} model.PrepList
// @Security    BearerAuth
// @Router      /api/v1/nutrition/prep [get]
func (h *PrepHandler) List(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.ListPrep(r.Context(), middleware.MustGetUserID(r.Context()))
	respond(w, list, err, http.StatusOK)
}

// Add godoc
// @Summary     Add a batch of 1 to 30 portions from a saved meal; it starts as to cook
// @Description The batch copies the meal's name, heading, and items, so later changes to the meal do not change it.
// @Tags        nutrition
// @Param       Idempotency-Key header string true "Equal to operation_key"
// @Param       body body model.AddPrepBatchRequest true "meal, portions, optional note"
// @Success     201 {object} model.PrepBatch
// @Failure     404 {object} map[string]string
// @Failure     409 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/nutrition/prep/batches [post]
func (h *PrepHandler) Add(w http.ResponseWriter, r *http.Request) {
	var req model.AddPrepBatchRequest
	if !decodeMutation(w, r, &req, "") || !matchIdempotencyKey(w, r, req.OperationKey) {
		return
	}
	batch, _, err := h.svc.AddBatch(r.Context(), middleware.MustGetUserID(r.Context()), req)
	respond(w, batch, err, http.StatusCreated)
}

// Change godoc
// @Summary     Mark a batch cooked or not, change its portions, portions left, or note
// @Description At least one of cooked, portions, portions_left, note; they apply in that order. Days already logged do not change.
// @Tags        nutrition
// @Param       id path string true "Batch id"
// @Param       Idempotency-Key header string true "Equal to operation_key"
// @Param       body body model.ChangePrepBatchRequest true "Fields to change with expected_revision"
// @Success     200 {object} model.PrepBatch
// @Failure     404 {object} map[string]string
// @Failure     409 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/nutrition/prep/batches/{id} [put]
func (h *PrepHandler) Change(w http.ResponseWriter, r *http.Request) {
	id, ok := foodIDParam(w, r, "prep batch not found")
	if !ok {
		return
	}
	var req model.ChangePrepBatchRequest
	if !decodeMutation(w, r, &req, "") || !matchIdempotencyKey(w, r, req.OperationKey) {
		return
	}
	batch, _, err := h.svc.ChangeBatch(r.Context(), middleware.MustGetUserID(r.Context()), id, req)
	respond(w, batch, err, http.StatusOK)
}

// Remove godoc
// @Summary     Remove a batch; entries it logged stay on their days
// @Tags        nutrition
// @Param       id path string true "Batch id"
// @Param       expected_revision query int true "Current revision"
// @Param       Idempotency-Key header string true "Operation key"
// @Success     204
// @Failure     404 {object} map[string]string
// @Failure     409 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/nutrition/prep/batches/{id} [delete]
func (h *PrepHandler) Remove(w http.ResponseWriter, r *http.Request) {
	id, ok := foodIDParam(w, r, "prep batch not found")
	if !ok {
		return
	}
	revision, key, ok := deleteParams(w, r)
	if !ok {
		return
	}
	if _, err := h.svc.RemoveBatch(r.Context(), middleware.MustGetUserID(r.Context()), id, revision, key); err != nil {
		handleServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Log godoc
// @Summary     Log one portion of a batch to a day as one food entry per item, all or nothing
// @Description Takes one off the batch's portions left, never below zero, and marks a batch still to cook as cooked. Typed totals already on the day are converted into one quick_add entry (converted).
// @Tags        nutrition
// @Param       date path string true "Local calendar date YYYY-MM-DD"
// @Param       Idempotency-Key header string true "Equal to operation_key"
// @Param       body body model.LogPrepRequest true "batch, optional section"
// @Success     201 {object} model.PrepLogged
// @Failure     404 {object} map[string]string
// @Failure     409 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/nutrition/days/{date}/prep-logs [post]
func (h *PrepHandler) Log(w http.ResponseWriter, r *http.Request) {
	var req model.LogPrepRequest
	if !decodeMutation(w, r, &req, "") || !matchIdempotencyKey(w, r, req.OperationKey) {
		return
	}
	logged, _, err := h.svc.LogPortion(r.Context(), middleware.MustGetUserID(r.Context()), chi.URLParam(r, "date"), req)
	respond(w, logged, err, http.StatusCreated)
}

// Draft godoc
// @Summary     Build a prep draft from the daily target: one meal for each chosen heading; stores nothing
// @Description Claude chooses the foods and writes the words where the provider is configured and the athlete is under the day's limit; otherwise the service's own engine does, and fallback_reason says why. Every number is computed by the service from food facts. Not idempotent: nothing is stored.
// @Tags        nutrition
// @Param       body body model.PrepDraftRequest true "days, sections, optional food choices, exclusions, request, variant"
// @Success     200 {object} model.PrepDraft
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/nutrition/prep/drafts [post]
func (h *PrepHandler) Draft(w http.ResponseWriter, r *http.Request) {
	if h.drafts == nil {
		handleServiceError(w, &model.NotFoundError{Message: "prep drafts are not available"})
		return
	}
	var req model.PrepDraftRequest
	if !decodeMutation(w, r, &req, "") {
		return
	}
	// Recorders and some middleware do not support deadlines; the server's
	// own timeout then applies.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(h.draftTimeout + writeDeadlineMargin))
	draft, err := h.drafts.Draft(r.Context(), middleware.MustGetUserID(r.Context()), req)
	respond(w, draft, err, http.StatusOK)
}

// AcceptDraft godoc
// @Summary     Save a draft as the athlete left it: one saved meal and one batch to cook for each meal, all or nothing
// @Description A name already in use is saved as "name 2", "name 3", and so on. Any refusal leaves nothing stored.
// @Tags        nutrition
// @Param       Idempotency-Key header string true "Equal to operation_key"
// @Param       body body model.AcceptPrepDraftRequest true "meals with name, optional section, items, portions, optional note"
// @Success     201 {object} model.AcceptedPrepDraft
// @Failure     409 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/nutrition/prep/drafts/accept [post]
func (h *PrepHandler) AcceptDraft(w http.ResponseWriter, r *http.Request) {
	if h.drafts == nil {
		handleServiceError(w, &model.NotFoundError{Message: "prep drafts are not available"})
		return
	}
	var req model.AcceptPrepDraftRequest
	if !decodeMutation(w, r, &req, "") || !matchIdempotencyKey(w, r, req.OperationKey) {
		return
	}
	accepted, err := h.drafts.Accept(r.Context(), middleware.MustGetUserID(r.Context()), req)
	respond(w, accepted, err, http.StatusCreated)
}
