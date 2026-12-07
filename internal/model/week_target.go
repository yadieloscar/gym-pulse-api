package model

import (
	"encoding/json"
	"sort"
	"time"
)

const (
	// MaxWeekTargets bounds the week entries of one sport unit: two years.
	MaxWeekTargets = 104

	// IntensityEasy marks a sport unit that is meant to feel easy. It is the
	// only intensity a sport target may carry.
	IntensityEasy = "easy"
)

// WeekTarget is the planned duration of a sport unit for one Monday-to-Sunday
// week, named by its Monday. A week without an entry uses the unit's base
// target.
type WeekTarget struct {
	WeekStart             string `json:"week_start"`
	TargetDurationMinutes int    `json:"target_duration_minutes"`
	// Recovery marks a week whose session is short on purpose. Nothing is
	// computed from it.
	Recovery bool `json:"recovery"`
}

// WeekTargetList is the week entries of a program unit, oldest week first. In
// a request a nil list means the key was left out, which keeps the entries a
// stored unit already has; an empty list clears them. It always encodes as a
// JSON array, so a client can tell that the API supports week entries from
// the field's presence.
type WeekTargetList []WeekTarget

// MarshalJSON encodes a nil list as [] rather than null.
func (l WeekTargetList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]WeekTarget(l))
}

// WeekStartOf returns the Monday of the week a date falls in.
func WeekStartOf(date time.Time) time.Time {
	return date.AddDate(0, 0, 1-isoWeekday(date))
}

// ValidateWeekTargets checks the week entries a client supplied for a sport
// unit and sorts them oldest week first. Every week_start is a Monday and
// names its week once.
func ValidateWeekTargets(entries WeekTargetList) error {
	if len(entries) > MaxWeekTargets {
		return validationError("workouts", "week_targets holds at most 104 weeks")
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		start, err := ParseDate(entry.WeekStart)
		if err != nil || isoWeekday(start) != 1 {
			return validationError("workouts", "week_targets week_start must be a YYYY-MM-DD Monday")
		}
		if seen[entry.WeekStart] {
			return validationError("workouts", "week_targets must not repeat a week")
		}
		seen[entry.WeekStart] = true
		if entry.TargetDurationMinutes < 1 || entry.TargetDurationMinutes > 1440 {
			return validationError("workouts", "week_targets target_duration_minutes must be between 1 and 1440")
		}
	}
	// YYYY-MM-DD dates order as text.
	sort.Slice(entries, func(i, j int) bool { return entries[i].WeekStart < entries[j].WeekStart })
	return nil
}

// TargetFor returns the sport target a session of this unit snapshots for a
// slot date: the unit's target with the planned duration of that date's week
// when the unit has an entry for it. The unit must be a sport unit.
func (w ProgramWorkout) TargetFor(date time.Time) SportTarget {
	target := w.Sport.Copy()
	week := WeekStartOf(date).Format(time.DateOnly)
	for _, entry := range w.WeekTargets {
		if entry.WeekStart == week {
			target.TargetDurationMinutes = entry.TargetDurationMinutes
			break
		}
	}
	return target
}
