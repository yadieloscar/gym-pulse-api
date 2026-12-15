package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// The settings a sport activity may record.
const (
	SettingIndoor  = "indoor"
	SettingOutdoor = "outdoor"
)

// ActivitySource records where a sport activity came from.
type ActivitySource string

const (
	// ActivitySourceManual is an activity the athlete typed in.
	ActivitySourceManual ActivitySource = "manual"
	// ActivitySourceAppleHealth is a workout imported from Apple Health.
	ActivitySourceAppleHealth ActivitySource = "apple_health"
)

// MaxHealthSessions is how many recorded sessions one log may hold. A watch and
// a ring can both record the same game.
const MaxHealthSessions = 5

// HealthSession names one session recorded in a health store.
type HealthSession struct {
	Source     ActivitySource `json:"source" enums:"apple_health"`
	ExternalID string         `json:"external_id"`
}

// HealthSessions is the list a response carries. It is never null, so a client
// can tell a server that supports attached sessions from one that does not.
type HealthSessions []HealthSession

// MarshalJSON writes a nil list as [], which also covers responses stored for
// replay before the field existed.
func (s HealthSessions) MarshalJSON() ([]byte, error) {
	if s == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]HealthSession(s))
}

// SportActivity is one completed athlete-owned sport occurrence. Imported
// activities carry the health store's identity and any supplied measurements.
type SportActivity struct {
	ID              uuid.UUID      `json:"id"`
	Date            string         `json:"date"`
	SportID         string         `json:"sport_id"`
	SportName       string         `json:"sport_name"`
	DurationMinutes int            `json:"duration_minutes"`
	Notes           *string        `json:"notes,omitempty"`
	Source          ActivitySource `json:"source"`
	ExternalID      *string        `json:"external_id,omitempty"`
	DistanceMeters  *int           `json:"distance_meters,omitempty"`
	EnergyKcal      *int           `json:"energy_kcal,omitempty"`
	AvgHeartRateBPM *int           `json:"avg_heart_rate_bpm,omitempty"`
	// PerceivedEffort is the athlete's whole-session effort, 1 to 10, when given.
	PerceivedEffort *int `json:"perceived_effort,omitempty"`
	// Setting is where the athlete did it, indoor or outdoor, when given.
	Setting *string `json:"setting,omitempty" enums:"indoor,outdoor"`
	// ScheduledWorkoutID is the scheduled sport session this activity fulfilled.
	ScheduledWorkoutID *uuid.UUID `json:"scheduled_workout_id,omitempty"`
	// StartedAt is when the sport began, when known. Date is the fact that counts.
	StartedAt *time.Time `json:"started_at,omitempty"`
	// HealthSessions are the Apple Health sessions attached to this log.
	HealthSessions HealthSessions `json:"health_sessions"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

// CreateSportActivityRequest records a completed sport. Date defaults to the
// athlete's current civil date in their saved training-profile timezone.
// Source defaults to manual; a non-manual source requires external_id.
type CreateSportActivityRequest struct {
	Date            string         `json:"date,omitempty"`
	SportID         string         `json:"sport_id"`
	SportName       string         `json:"sport_name"`
	DurationMinutes int            `json:"duration_minutes"`
	Notes           *string        `json:"notes,omitempty"`
	OperationKey    string         `json:"operation_key"`
	Source          ActivitySource `json:"source,omitempty"`
	ExternalID      *string        `json:"external_id,omitempty"`
	DistanceMeters  *int           `json:"distance_meters,omitempty"`
	EnergyKcal      *int           `json:"energy_kcal,omitempty"`
	AvgHeartRateBPM *int           `json:"avg_heart_rate_bpm,omitempty"`
	// ScheduledWorkoutID records the activity against an owned open scheduled
	// sport session for the same sport.
	ScheduledWorkoutID *uuid.UUID `json:"scheduled_workout_id,omitempty"`
	// PerceivedEffort is an optional whole-session effort from 1 to 10.
	PerceivedEffort *int `json:"perceived_effort,omitempty"`
	// Setting is optional: indoor or outdoor.
	Setting *string `json:"setting,omitempty" enums:"indoor,outdoor"`
	// StartedAt is an optional RFC 3339 instant with an offset, not in the future.
	StartedAt *string `json:"started_at,omitempty"`
	// HealthSessions attaches 1 to 5 Apple Health sessions to a manual activity.
	HealthSessions []HealthSession `json:"health_sessions,omitempty"`
}

// SetHealthSessionsRequest replaces the sessions attached to a manual activity.
// An empty list detaches them all.
type SetHealthSessionsRequest struct {
	HealthSessions []HealthSession `json:"health_sessions"`
}

// LinkSportActivityRequest links an owned unlinked activity to an owned open
// sport session of the same sport. ExpectedRevision is the session's.
type LinkSportActivityRequest struct {
	ScheduledWorkoutID uuid.UUID `json:"scheduled_workout_id"`
	ExpectedRevision   int64     `json:"expected_revision"`
	OperationKey       string    `json:"operation_key"`
}

// UnlinkSportActivityRequest clears an activity's session link. ExpectedRevision
// is the linked session's.
type UnlinkSportActivityRequest struct {
	ExpectedRevision int64  `json:"expected_revision"`
	OperationKey     string `json:"operation_key"`
}

// SportSessionLinkResult is the authoritative activity and session after a link
// or unlink.
type SportSessionLinkResult struct {
	SportActivity    SportActivity    `json:"sport_activity"`
	ScheduledWorkout ScheduledWorkout `json:"scheduled_workout"`
}

// SportActivityCreateOutcome says what a create request did.
type SportActivityCreateOutcome int

const (
	// SportActivityCreated means a new activity was recorded.
	SportActivityCreated SportActivityCreateOutcome = iota
	// SportActivityReplayed means an identical idempotent retry returned the original.
	SportActivityReplayed
	// SportActivityExisting means an imported workout with the same source and
	// external identity already existed, or is attached to a log; nothing was
	// written.
	SportActivityExisting
)
