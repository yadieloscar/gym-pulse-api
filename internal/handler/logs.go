package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/gym-pulse/gym-pulse-api/internal/middleware"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
	"github.com/gym-pulse/gym-pulse-api/internal/service"
)

type LogHandler struct {
	svc service.LogService
}

func NewLogHandler(svc service.LogService) *LogHandler {
	return &LogHandler{svc: svc}
}

// ListByWeek godoc
// @Summary     List day logs for a week
// @Description Returns all day logs in the week containing the given Monday date.
// @Tags        logs
// @Produce     json
// @Param       week query string true "Week start date (Monday) in YYYY-MM-DD format"
// @Success     200 {array}  model.DayLogSummary
// @Failure     400 {object} map[string]string
// @Failure     401 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/logs [get]
func (h *LogHandler) ListByWeek(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())

	weekParam := r.URL.Query().Get("week")
	if weekParam == "" {
		writeError(w, http.StatusBadRequest, "week query parameter is required", "BAD_REQUEST", nil)
		return
	}

	logs, err := h.svc.ListByWeek(r.Context(), userID, weekParam)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, logs)
}

// GetByDate godoc
// @Summary     Get a day log
// @Description Returns the full day log for a specific date including template and overrides.
// @Tags        logs
// @Produce     json
// @Param       date path string true "Date in YYYY-MM-DD format"
// @Success     200 {object} model.DayLog
// @Failure     401 {object} map[string]string
// @Failure     404 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/logs/{date} [get]
func (h *LogHandler) GetByDate(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())
	date := chi.URLParam(r, "date")

	log, err := h.svc.GetByDate(r.Context(), userID, date)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, log)
}

// Create godoc
// @Summary     Create a day log
// @Description Logs a workout session for the given date. Only one log per date is allowed. A set names a saved-workout exercise by exercise_id, or an exercise added during the workout by exercise_name, exercise_category, and exercise_modality.
// @Tags        logs
// @Accept      json
// @Produce     json
// @Param       Idempotency-Key header string false "Optional; equal to operation_key. A replay returns the first response."
// @Param       body body model.CreateDayLogRequest true "Day log payload"
// @Success     201 {object} model.DayLog
// @Failure     400 {object} map[string]string
// @Failure     401 {object} map[string]string
// @Failure     409 {object} map[string]string "A log already exists for this date, or the key was used with a different payload"
// @Security    BearerAuth
// @Router      /api/v1/logs [post]
func (h *LogHandler) Create(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())

	var req model.CreateDayLogRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	// Released clients send neither location and keep the legacy create; a
	// key in either location must be present and equal in both.
	if r.Header.Get("Idempotency-Key") != "" || req.OperationKey != "" {
		if !matchIdempotencyKey(w, r, req.OperationKey) {
			return
		}
	}

	log, err := h.svc.Create(r.Context(), userID, req)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusCreated, log)
}

// Update godoc
// @Summary     Update a day log
// @Description Partially updates a day log. Omitted detail is preserved; explicit arrays replace or clear it. Replacing the workout clears omitted exercise detail.
// @Tags        logs
// @Accept      json
// @Produce     json
// @Param       date path string                    true "Date in YYYY-MM-DD format"
// @Param       body body model.UpdateDayLogRequest true "Update payload"
// @Success     200 {object} model.DayLog
// @Failure     400 {object} map[string]string
// @Failure     401 {object} map[string]string
// @Failure     404 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/logs/{date} [put]
func (h *LogHandler) Update(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())
	date := chi.URLParam(r, "date")

	var req model.UpdateDayLogRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}

	log, err := h.svc.Update(r.Context(), userID, date, req)
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, log)
}

// ExerciseHistory godoc
// @Summary     Most recent completed sets per exercise
// @Description Returns, for each comma-separated exercise id, the completed sets from the most recent day that exercise was performed — powers "last time you did X" hints.
// @Tags        logs
// @Produce     json
// @Param       ids query string true "Comma-separated exercise UUIDs"
// @Success     200 {array}  model.ExerciseHistory
// @Failure     401 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/exercises/history [get]
func (h *LogHandler) ExerciseHistory(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())

	history, err := h.svc.ExerciseHistory(r.Context(), userID, r.URL.Query().Get("ids"))
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, history)
}

// ExerciseRecords godoc
// @Summary     All-time records per exercise
// @Description Returns each comma-separated exercise's heaviest weight and best estimated 1RM (Epley), from completed weighted sets.
// @Tags        logs
// @Produce     json
// @Param       ids query string true "Comma-separated exercise UUIDs"
// @Success     200 {array}  model.ExerciseRecord
// @Failure     401 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/exercises/records [get]
func (h *LogHandler) ExerciseRecords(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())

	records, err := h.svc.ExerciseRecords(r.Context(), userID, r.URL.Query().Get("ids"))
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, records)
}

// ExerciseProgression godoc
// @Summary     Weekly heaviest set per exercise
// @Description Returns, for each comma-separated exercise, the heaviest completed weighted set of each Monday-start week in the last N weeks (default 12, 1 to 52), oldest first. Weeks and exercises without one are omitted.
// @Tags        logs
// @Produce     json
// @Param       ids   query string true  "Comma-separated exercise UUIDs (at most 100)"
// @Param       weeks query int    false "Number of weeks, 1 to 52 (default 12)"
// @Success     200 {array}  model.ExerciseProgression
// @Failure     401 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/exercises/progression [get]
func (h *LogHandler) ExerciseProgression(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())

	query := r.URL.Query()
	progressions, err := h.svc.ExerciseProgression(r.Context(), userID, query.Get("ids"), query.Get("weeks"))
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, progressions)
}

// LiftRecords godoc
// @Summary     The record of every lift
// @Description Returns the best set of every strength lift the athlete has done, across planned, off-plan, and imported workouts: the heaviest set, or the most reps or longest time for a lift never done with weight. Never an estimate. Each has the set it replaced, the best set from any other workout, and the best set of each of the last N weeks.
// @Tags        logs
// @Produce     json
// @Param       weeks query int false "Number of weeks of weekly best sets, 1 to 52 (default 12)"
// @Success     200 {array}  model.LiftRecord
// @Failure     401 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/exercises/lift-records [get]
func (h *LogHandler) LiftRecords(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())

	records, err := h.svc.LiftRecords(r.Context(), userID, r.URL.Query().Get("weeks"))
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, records)
}

// Delete godoc
// @Summary     Delete a day log
// @Description Permanently deletes the day log for the given date.
// @Tags        logs
// @Param       date path string true "Date in YYYY-MM-DD format"
// @Success     204
// @Failure     401 {object} map[string]string
// @Failure     404 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/logs/{date} [delete]
func (h *LogHandler) Delete(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())
	date := chi.URLParam(r, "date")

	if err := h.svc.Delete(r.Context(), userID, date); err != nil {
		handleServiceError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// ExerciseSessions godoc
// @Summary     One lift's past sessions, newest first
// @Description Returns one page of the days the athlete performed a lift, each with its completed sets, and the heaviest weighted set of the whole history. The lift is named by exercise_id, catalog_id, name, or any mix; a set that matches any of them belongs to it.
// @Tags        logs
// @Produce     json
// @Param       exercise_id query string false "Saved-workout exercise UUID"
// @Param       catalog_id  query string false "Exercise catalog UUID"
// @Param       name        query []string false "Exercise name, matched without case; repeat for up to 20 names" collectionFormat(multi)
// @Param       before      query string false "Return days strictly before this YYYY-MM-DD date"
// @Param       limit       query int    false "Days per page, 1 to 50 (default 20)"
// @Success     200 {object} model.ExerciseSessionsPage
// @Failure     401 {object} map[string]string
// @Failure     422 {object} map[string]string
// @Security    BearerAuth
// @Router      /api/v1/exercises/sessions [get]
func (h *LogHandler) ExerciseSessions(w http.ResponseWriter, r *http.Request) {
	userID := middleware.MustGetUserID(r.Context())

	query := r.URL.Query()
	page, err := h.svc.ExerciseSessions(r.Context(), userID, service.ExerciseSessionsParams{
		ExerciseID: query.Get("exercise_id"),
		CatalogID:  query.Get("catalog_id"),
		Names:      query["name"],
		Before:     query.Get("before"),
		Limit:      query.Get("limit"),
	})
	if err != nil {
		handleServiceError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, page)
}
