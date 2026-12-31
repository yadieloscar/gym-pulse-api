package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type apiError struct {
	Error    string `json:"error"`
	Code     string `json:"code,omitempty"`
	Details  any    `json:"details,omitempty"`
	Resource any    `json:"resource,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("failed to encode response", "error", err)
	}
}

func writeError(w http.ResponseWriter, status int, message, code string, details any) {
	writeJSON(w, status, apiError{
		Error:   message,
		Code:    code,
		Details: details,
	})
}

func handleServiceError(w http.ResponseWriter, err error) {
	var notFound *model.NotFoundError
	if errors.As(err, &notFound) {
		writeError(w, http.StatusNotFound, notFound.Message, "NOT_FOUND", nil)
		return
	}

	var validation *model.ValidationError
	if errors.As(err, &validation) {
		details := map[string]any{"field": validation.Field}
		if validation.Meal != nil {
			details["meal"] = *validation.Meal
		}
		if validation.Index != nil {
			details["index"] = *validation.Index
		}
		writeError(w, http.StatusUnprocessableEntity, validation.Message, "VALIDATION_ERROR", details)
		return
	}

	var mealLimit *model.SavedMealLimitError
	if errors.As(err, &mealLimit) {
		writeError(w, http.StatusConflict, mealLimit.Error(), "SAVED_MEAL_LIMIT_REACHED", map[string]int{"limit": mealLimit.Limit})
		return
	}

	var batchLimit *model.PrepBatchLimitError
	if errors.As(err, &batchLimit) {
		writeError(w, http.StatusConflict, batchLimit.Error(), "PREP_BATCH_LIMIT_REACHED", map[string]int{"limit": batchLimit.Limit})
		return
	}

	var importFile *model.ImportFileError
	if errors.As(err, &importFile) {
		writeError(w, http.StatusUnprocessableEntity, importFile.Message, importFile.Code, importFile.Details)
		return
	}

	var foodsDay *model.DayHasFoodEntriesError
	if errors.As(err, &foodsDay) {
		writeJSON(w, http.StatusConflict, apiError{Error: foodsDay.Error(), Code: "DAY_HAS_FOOD_ENTRIES", Resource: foodsDay.Day})
		return
	}

	var budget *model.FoodLookupBudgetError
	if errors.As(err, &budget) {
		writeError(w, http.StatusNotFound, "food not found", "NOT_FOUND", map[string]int{"retry_after_seconds": budget.RetryAfterSeconds})
		return
	}

	var generationLimit *model.GenerationLimitError
	if errors.As(err, &generationLimit) {
		writeError(w, http.StatusTooManyRequests, generationLimit.Error(), "GENERATION_LIMIT_REACHED", map[string]any{
			"limit": generationLimit.Limit, "resets_at": generationLimit.ResetsAt,
		})
		return
	}

	var generationUnavailable *model.GenerationUnavailableError
	if errors.As(err, &generationUnavailable) {
		writeError(w, http.StatusServiceUnavailable, generationUnavailable.Error(), "GENERATION_UNAVAILABLE", map[string]string{"reason": generationUnavailable.Reason})
		return
	}

	var resolution *model.ResolutionConflictError
	if errors.As(err, &resolution) {
		details := map[string]any{"status": resolution.Status, "resolution": resolution.Resolution}
		writeJSON(w, http.StatusConflict, apiError{Error: resolution.Message, Code: "RESOLUTION_CONFLICT", Details: details, Resource: resolution.Authoritative})
		return
	}

	var sportSession *model.SportSessionConflictError
	if errors.As(err, &sportSession) {
		details := map[string]any{"status": sportSession.Status}
		if sportSession.Reason != "" {
			details["reason"] = sportSession.Reason
		}
		writeJSON(w, http.StatusConflict, apiError{Error: sportSession.Message, Code: "SPORT_SESSION_CONFLICT", Details: details, Resource: sportSession.Authoritative})
		return
	}

	var healthSession *model.HealthSessionConflictError
	if errors.As(err, &healthSession) {
		writeJSON(w, http.StatusConflict, apiError{Error: healthSession.Message, Code: "HEALTH_SESSION_CONFLICT", Details: map[string]string{"reason": healthSession.Reason}, Resource: healthSession.Authoritative})
		return
	}

	var weeklyChange *model.WeeklyChangeConflictError
	if errors.As(err, &weeklyChange) {
		details := map[string]any{"reason": weeklyChange.Reason, "program_exercise_id": weeklyChange.ProgramExerciseID}
		if weeklyChange.ScheduledWorkoutID != nil {
			details["scheduled_workout_id"] = weeklyChange.ScheduledWorkoutID
		}
		writeError(w, http.StatusConflict, weeklyChange.Message, "WEEKLY_CHANGE_CONFLICT", details)
		return
	}

	var conflict *model.ConflictError
	if errors.As(err, &conflict) {
		code := "CONFLICT"
		var details any
		switch {
		case conflict.Actual > 0 || conflict.Message == "resource revision conflict":
			code = "REVISION_CONFLICT"
			details = map[string]int64{"expected_revision": conflict.Expected, "actual_revision": conflict.Actual}
		case strings.Contains(conflict.Message, "idempotency"):
			code = "IDEMPOTENCY_CONFLICT"
		case strings.Contains(conflict.Message, "active session"):
			code = "ACTIVE_SESSION_CONFLICT"
		case strings.Contains(conflict.Message, "health export"):
			code = "HEALTH_EXPORT_CONFLICT"
		}
		writeJSON(w, http.StatusConflict, apiError{Error: conflict.Message, Code: code, Details: details, Resource: conflict.Authoritative})
		return
	}

	slog.Error("internal server error", "error", err)
	writeError(w, http.StatusInternalServerError, "internal server error", "INTERNAL_ERROR", nil)
}

const maxJSONBodyBytes = 1 << 20

var errTrailingJSONValue = errors.New("request body must contain one JSON value")

func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(v); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return errTrailingJSONValue
		}
		return err
	}
	return nil
}

func writeDecodeError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large", "REQUEST_TOO_LARGE", map[string]int64{"max_bytes": maxJSONBodyBytes})
		return
	}
	writeError(w, http.StatusBadRequest, "invalid request body", "BAD_REQUEST", nil)
}
