package handler

import (
	"net/http"

	"github.com/gym-pulse/gym-pulse-api/internal/middleware"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/service"
)

// WeeklyChangeHandler serves the changes an athlete accepts or skips for a
// week. See docs/CONTRACTS.md "Weekly changes".
type WeeklyChangeHandler struct{ svc service.WeeklyChangeService }

// NewWeeklyChangeHandler returns a WeeklyChangeHandler.
func NewWeeklyChangeHandler(svc service.WeeklyChangeService) *WeeklyChangeHandler {
	return &WeeklyChangeHandler{svc: svc}
}

// List godoc
// @Summary     List the athlete's answers to weekly changes
// @Description Returns the accepted, skipped, and undone changes of weeks whose Monday falls within from..to, oldest first, and the kinds this server accepts. Lifts only unless kinds asks for more.
// @Tags        schedule
// @Param       from query string true "First date, YYYY-MM-DD"
// @Param       to   query string true "Last date, YYYY-MM-DD"
// @Param       kinds query string false "Comma-separated kinds to read: lift_target, lighter_week. Default lift_target"
// @Success     200 {object} model.WeeklyChangesResponse
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/weekly-changes [get]
func (h *WeeklyChangeHandler) List(w http.ResponseWriter, r *http.Request) {
	changes, err := h.svc.List(r.Context(), middleware.MustGetUserID(r.Context()), r.URL.Query().Get("from"), r.URL.Query().Get("to"), r.URL.Query().Get("kinds"))
	respond(w, changes, err, http.StatusOK)
}

// Answer godoc
// @Summary     Accept or skip changes to a week
// @Description Applies the accepted changes to the week's unstarted workouts and the program, and remembers the skipped ones. An accepted lighter week removes the last sets of the workouts it names. All or nothing. See docs/CONTRACTS.md "Weekly changes".
// @Tags        schedule
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header string true "Equal to operation_key"
// @Param       body body model.AnswerWeeklyChangesRequest true "The answers"
// @Success     201 {object} model.WeeklyChangesResponse
// @Failure     404 {object} map[string]string
// @Failure     409 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/weekly-changes [post]
func (h *WeeklyChangeHandler) Answer(w http.ResponseWriter, r *http.Request) {
	var req model.AnswerWeeklyChangesRequest
	if !decodeMutation(w, r, &req, "") || !matchIdempotencyKey(w, r, req.OperationKey) {
		return
	}
	changes, err := h.svc.Answer(r.Context(), middleware.MustGetUserID(r.Context()), req)
	respond(w, changes, err, http.StatusCreated)
}

// Undo godoc
// @Summary     Undo one weekly change
// @Description Restores the earlier target wherever it is still the one the change wrote, until a workout of the week with the exercise has started. For a lighter week it puts the removed sets back into the workouts that have not started.
// @Tags        schedule
// @Accept      json
// @Produce     json
// @Param       id path string true "Weekly change ID"
// @Param       Idempotency-Key header string true "Equal to operation_key"
// @Param       body body model.UndoWeeklyChangeRequest true "The undo"
// @Success     200 {object} model.WeeklyChange
// @Failure     404 {object} map[string]string
// @Failure     409 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/weekly-changes/{id}/undo [post]
func (h *WeeklyChangeHandler) Undo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	var req model.UndoWeeklyChangeRequest
	if !decodeMutation(w, r, &req, "") || !matchIdempotencyKey(w, r, req.OperationKey) {
		return
	}
	change, err := h.svc.Undo(r.Context(), middleware.MustGetUserID(r.Context()), id, req)
	respond(w, change, err, http.StatusOK)
}
