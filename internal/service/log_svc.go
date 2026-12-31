package service

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

type LogService interface {
	ListByWeek(ctx context.Context, userID uuid.UUID, weekParam string) ([]model.DayLogSummary, error)
	GetByDate(ctx context.Context, userID uuid.UUID, date string) (*model.DayLog, error)
	Create(ctx context.Context, userID uuid.UUID, req model.CreateDayLogRequest) (*model.DayLog, error)
	Update(ctx context.Context, userID uuid.UUID, date string, req model.UpdateDayLogRequest) (*model.DayLog, error)
	Delete(ctx context.Context, userID uuid.UUID, date string) error
	ExerciseHistory(ctx context.Context, userID uuid.UUID, idsParam string) ([]model.ExerciseHistory, error)
	ExerciseRecords(ctx context.Context, userID uuid.UUID, idsParam string) ([]model.ExerciseRecord, error)
	ExerciseProgression(ctx context.Context, userID uuid.UUID, idsParam, weeksParam string) ([]model.ExerciseProgression, error)
	ExerciseSessions(ctx context.Context, userID uuid.UUID, params ExerciseSessionsParams) (*model.ExerciseSessionsPage, error)
	LiftRecords(ctx context.Context, userID uuid.UUID, weeksParam string) ([]model.LiftRecord, error)
}

// ExerciseSessionsParams carries the raw query values of
// GET /exercises/sessions; the service validates them.
type ExerciseSessionsParams struct {
	ExerciseID string
	CatalogID  string
	Names      []string
	Before     string
	Limit      string
}

type logService struct {
	repo         dao.LogDAO
	templateRepo dao.TemplateDAO
	validator    *validator.Validate
}

func NewLogService(repo dao.LogDAO, templateRepo dao.TemplateDAO, v *validator.Validate) LogService {
	return &logService{repo: repo, templateRepo: templateRepo, validator: v}
}

func (s *logService) ListByWeek(ctx context.Context, userID uuid.UUID, weekParam string) ([]model.DayLogSummary, error) {
	t, err := model.ParseDate(weekParam)
	if err != nil {
		return nil, &model.ValidationError{Message: "invalid date format, expected YYYY-MM-DD", Field: "week"}
	}
	monday := model.MondayOfWeek(t)
	return s.repo.ListByWeek(ctx, userID, monday)
}

func (s *logService) GetByDate(ctx context.Context, userID uuid.UUID, date string) (*model.DayLog, error) {
	if _, err := model.ParseDate(date); err != nil {
		return nil, &model.ValidationError{Message: "invalid date format, expected YYYY-MM-DD", Field: "date"}
	}
	return s.repo.GetByDate(ctx, userID, date)
}

func (s *logService) Create(ctx context.Context, userID uuid.UUID, req model.CreateDayLogRequest) (*model.DayLog, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "invalid log data", Field: "body"}
	}

	parsedDate, err := model.ParseDate(req.Date)
	if err != nil {
		return nil, &model.ValidationError{Message: "invalid date format, expected YYYY-MM-DD", Field: "date"}
	}

	// Compare against today as a UTC calendar date — request dates are parsed as
	// UTC (model.ParseDate) and the client sends UTC `toISOString` dates, so both
	// sides must use the same basis (a local "today" would skew by a day past
	// UTC midnight).
	if parsedDate.After(model.UTCToday()) {
		return nil, &model.ValidationError{Message: "cannot log future dates", Field: "date"}
	}

	if !model.IsValidTypeID(req.TypeID) {
		return nil, &model.ValidationError{Message: "invalid workout type: " + req.TypeID, Field: "type_id"}
	}
	if !model.IsValidSubtypeID(req.SubtypeID) {
		return nil, &model.ValidationError{Message: "invalid workout subtype: " + req.SubtypeID, Field: "subtype_id"}
	}

	if req.TypeID == "rest" {
		if req.TemplateID != nil {
			return nil, &model.ValidationError{Message: "rest days cannot have templates", Field: "template_id"}
		}
		if len(req.Overrides) > 0 {
			return nil, &model.ValidationError{Message: "rest days cannot have exercise overrides", Field: "overrides"}
		}
		if len(req.SetLogs) > 0 {
			return nil, &model.ValidationError{Message: "rest days cannot have set logs", Field: "set_logs"}
		}
	}

	if err := s.validateSetLogs(req.SetLogs); err != nil {
		return nil, err
	}

	// Verify template ownership if provided.
	if req.TemplateID != nil {
		_, err := s.templateRepo.GetByID(ctx, userID, *req.TemplateID)
		if err != nil {
			return nil, err
		}
	}

	dl := &model.DayLog{
		Date:         req.Date,
		TypeID:       req.TypeID,
		SubtypeID:    req.SubtypeID,
		TemplateID:   req.TemplateID,
		SessionNotes: req.SessionNotes,
		Overrides:    toOverrides(req.Overrides),
		SetLogs:      toSetLogs(req.SetLogs),
	}

	if req.OperationKey == "" {
		if err := s.repo.Create(ctx, userID, dl); err != nil {
			return nil, err
		}
		return dl, nil
	}

	// A keyed create is an offline finish that may be delivered more than
	// once; the DAO returns the first response instead of a second log.
	hash, err := hashPayload(req)
	if err != nil {
		return nil, err
	}
	if _, err := s.repo.CreateOnce(ctx, userID, dl, req.OperationKey, hash); err != nil {
		return nil, err
	}
	return dl, nil
}

func (s *logService) Update(ctx context.Context, userID uuid.UUID, date string, req model.UpdateDayLogRequest) (*model.DayLog, error) {
	if _, err := model.ParseDate(date); err != nil {
		return nil, &model.ValidationError{Message: "invalid date format, expected YYYY-MM-DD", Field: "date"}
	}

	replace, err := s.resolveReplacement(ctx, userID, req)
	if err != nil {
		return nil, err
	}

	// Mirror Create's invariant: a rest day carries no exercise overrides.
	// Without this, replacing a day to rest while sending overrides would
	// persist a rest log with overrides — a state Create forbids.
	if replace != nil && replace.TypeID == "rest" && len(req.Overrides) > 0 {
		return nil, &model.ValidationError{Message: "rest days cannot have exercise overrides", Field: "overrides"}
	}
	if replace != nil && replace.TypeID == "rest" && len(req.SetLogs) > 0 {
		return nil, &model.ValidationError{Message: "rest days cannot have set logs", Field: "set_logs"}
	}

	if err := s.validateSetLogs(req.SetLogs); err != nil {
		return nil, err
	}

	sessionNotes := req.SessionNotes
	if sessionNotes != nil && *sessionNotes == "" {
		// Store the documented cleared state canonically as SQL NULL.
		sessionNotes = nil
	}
	update := model.DayLogUpdate{
		Overrides:        toOverrides(req.Overrides),
		ReplaceOverrides: req.OverridesSet || req.Overrides != nil || replace != nil,
		SetLogs:          toSetLogs(req.SetLogs),
		ReplaceSetLogs:   req.SetLogsSet || req.SetLogs != nil || replace != nil,
		SessionNotes:     sessionNotes,
		ReplaceNotes:     req.SessionNotesSet || req.SessionNotes != nil,
		Replacement:      replace,
	}
	if err := s.repo.Update(ctx, userID, date, update); err != nil {
		return nil, err
	}

	return s.repo.GetByDate(ctx, userID, date)
}

// resolveReplacement validates the optional workout-replacement fields on an
// update. When a template is given it is authoritative: ownership is checked
// and type/subtype derive from the template, ignoring any drifting values in
// the request. Type-only replacement (quick logs) is validated against the
// known type/subtype ids.
func (s *logService) resolveReplacement(ctx context.Context, userID uuid.UUID, req model.UpdateDayLogRequest) (*model.LogReplacement, error) {
	if req.TemplateID == nil && req.TypeID == nil && req.SubtypeID == nil {
		// nil replacement is the documented "nothing to replace" signal the
		// DAO branches on; a sentinel error would conflate it with failure.
		return nil, nil //nolint:nilnil
	}

	if req.TemplateID != nil {
		tpl, err := s.templateRepo.GetByID(ctx, userID, *req.TemplateID)
		if err != nil {
			return nil, err
		}
		return &model.LogReplacement{TypeID: tpl.TypeID, SubtypeID: tpl.SubtypeID, TemplateID: req.TemplateID}, nil
	}

	if req.TypeID == nil || req.SubtypeID == nil {
		return nil, &model.ValidationError{Message: "replacing a workout requires type_id and subtype_id (or a template_id)", Field: "type_id"}
	}
	if !model.IsValidTypeID(*req.TypeID) {
		return nil, &model.ValidationError{Message: "invalid workout type: " + *req.TypeID, Field: "type_id"}
	}
	if !model.IsValidSubtypeID(*req.SubtypeID) {
		return nil, &model.ValidationError{Message: "invalid workout subtype: " + *req.SubtypeID, Field: "subtype_id"}
	}
	return &model.LogReplacement{TypeID: *req.TypeID, SubtypeID: *req.SubtypeID, TemplateID: nil}, nil
}

func (s *logService) Delete(ctx context.Context, userID uuid.UUID, date string) error {
	if _, err := model.ParseDate(date); err != nil {
		return &model.ValidationError{Message: "invalid date format, expected YYYY-MM-DD", Field: "date"}
	}
	return s.repo.Delete(ctx, userID, date)
}

// ExerciseHistory returns the most recent completed sets for each exercise id
// in the comma-separated idsParam (e.g. "uuid,uuid"). Unknown/empty ids yield
// no rows rather than an error.
func (s *logService) ExerciseHistory(ctx context.Context, userID uuid.UUID, idsParam string) ([]model.ExerciseHistory, error) {
	ids, err := parseExerciseIDs(idsParam)
	if err != nil {
		return nil, err
	}
	return s.repo.ExerciseHistory(ctx, userID, ids)
}

// ExerciseRecords returns each requested exercise's all-time bests (heaviest
// weight + best estimated 1RM), computed from its completed weighted sets.
func (s *logService) ExerciseRecords(ctx context.Context, userID uuid.UUID, idsParam string) ([]model.ExerciseRecord, error) {
	ids, err := parseExerciseIDs(idsParam)
	if err != nil {
		return nil, err
	}
	perfs, err := s.repo.RecordSets(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	return reduceRecords(perfs, ids), nil
}

const (
	defaultProgressionWeeks = 12
	maxProgressionWeeks     = 52
)

// ExerciseProgression returns, for each requested exercise that has any, the
// heaviest completed weighted set of each week in the window: the current
// week and the weeks-1 weeks before it, on the week boundary GetVolume uses.
// Exercises follow the order of idsParam; a repeated id appears once.
func (s *logService) ExerciseProgression(ctx context.Context, userID uuid.UUID, idsParam, weeksParam string) ([]model.ExerciseProgression, error) {
	ids, err := parseExerciseIDs(idsParam)
	if err != nil {
		return nil, err
	}
	weeks, err := parseProgressionWeeks(weeksParam)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []model.ExerciseProgression{}, nil
	}

	found, err := s.repo.WeeklyHeaviestSets(ctx, userID, ids, progressionSince(weeks))
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]model.ExerciseProgression, len(found))
	for _, p := range found {
		byID[p.ExerciseID] = p
	}
	progressions := []model.ExerciseProgression{}
	for _, id := range ids {
		p, ok := byID[id]
		if !ok || len(p.Weeks) == 0 {
			continue
		}
		progressions = append(progressions, p)
		delete(byID, id)
	}
	return progressions, nil
}

func parseProgressionWeeks(weeksParam string) (int, error) {
	if weeksParam == "" {
		return defaultProgressionWeeks, nil
	}
	n, err := strconv.Atoi(weeksParam)
	if err != nil || n < 1 || n > maxProgressionWeeks {
		return 0, &model.ValidationError{Message: "weeks must be an integer from 1 to 52", Field: "weeks"}
	}
	return n, nil
}

// progressionSince is the Monday that starts a window of weeks ending with
// the current week, on the server clock.
func progressionSince(weeks int) time.Time {
	return model.MondayOfWeek(time.Now()).AddDate(0, 0, -7*(weeks-1))
}

const (
	defaultExerciseSessionsLimit = 20
	maxExerciseSessionsLimit     = 50
	maxExerciseNameLength        = 200
	maxExerciseNames             = 20
)

// ExerciseSessions returns one page of the days the athlete performed a
// lift, newest first. The lift is named by a saved-workout exercise id, a
// catalog id, one or more names, or any mix; a set that matches any of them belongs to
// it, so planned and off-plan work appear together.
func (s *logService) ExerciseSessions(ctx context.Context, userID uuid.UUID, params ExerciseSessionsParams) (*model.ExerciseSessionsPage, error) {
	filter := model.ExerciseSessionsFilter{Limit: defaultExerciseSessionsLimit}
	if id, ok, err := parseOptionalUUID(params.ExerciseID, "exercise_id"); err != nil {
		return nil, err
	} else if ok {
		filter.ExerciseID = &id
	}
	if id, ok, err := parseOptionalUUID(params.CatalogID, "catalog_id"); err != nil {
		return nil, err
	} else if ok {
		filter.CatalogID = &id
	}
	for _, raw := range params.Names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if utf8.RuneCountInString(name) > maxExerciseNameLength {
			return nil, &model.ValidationError{Message: "name must be at most 200 characters", Field: "name"}
		}
		if name != "" && !slices.Contains(filter.Names, name) {
			filter.Names = append(filter.Names, name)
		}
	}
	if len(filter.Names) > maxExerciseNames {
		return nil, &model.ValidationError{Message: "at most 20 names are allowed", Field: "name"}
	}
	if filter.ExerciseID == nil && filter.CatalogID == nil && len(filter.Names) == 0 {
		return nil, &model.ValidationError{Message: "one of exercise_id, catalog_id, or name is required", Field: "exercise_id"}
	}
	if params.Before != "" {
		before, err := model.ParseDate(params.Before)
		if err != nil {
			return nil, &model.ValidationError{Message: "invalid date format, expected YYYY-MM-DD", Field: "before"}
		}
		filter.Before = &before
	}
	if params.Limit != "" {
		n, err := strconv.Atoi(params.Limit)
		if err != nil || n < 1 || n > maxExerciseSessionsLimit {
			return nil, &model.ValidationError{Message: "limit must be an integer from 1 to 50", Field: "limit"}
		}
		filter.Limit = n
	}
	return s.repo.ExerciseSessions(ctx, userID, filter)
}

// parseOptionalUUID reads an optional UUID query value. ok is false when the
// value is absent.
func parseOptionalUUID(raw, field string) (id uuid.UUID, ok bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return uuid.Nil, false, nil
	}
	id, err = uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, false, &model.ValidationError{Message: "invalid " + field, Field: field}
	}
	return id, true, nil
}

// MaxExerciseIDsPerRequest bounds the window queries behind exercise history
// and records. One workout never has more exercises than this; an unbounded
// list would let a single request fan out into thousands of per-id scans.
const MaxExerciseIDsPerRequest = 100

func parseExerciseIDs(idsParam string) ([]uuid.UUID, error) {
	ids := []uuid.UUID{}
	for raw := range strings.SplitSeq(idsParam, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, &model.ValidationError{Message: "invalid exercise id: " + raw, Field: "ids"}
		}
		ids = append(ids, id)
		if len(ids) > MaxExerciseIDsPerRequest {
			return nil, &model.ValidationError{Message: "ids must not exceed 100 exercise ids", Field: "ids"}
		}
	}
	return ids, nil
}

// estimate1RM is the Epley formula — one number that rises with heavier loads
// and with more reps.
func estimate1RM(weight float64, reps int) float64 {
	return weight * (1 + float64(reps)/30)
}

// reduceRecords collapses raw sets into one record per exercise that has any:
// the heaviest weight (ties broken by more reps) and the best estimated 1RM,
// each with the set and date that produced it. Order follows ids.
func reduceRecords(perfs []model.SetPerf, ids []uuid.UUID) []model.ExerciseRecord {
	byID := map[uuid.UUID][]model.SetPerf{}
	for _, p := range perfs {
		byID[p.ExerciseID] = append(byID[p.ExerciseID], p)
	}

	records := []model.ExerciseRecord{}
	for _, id := range ids {
		sets := byID[id]
		if len(sets) == 0 {
			continue
		}
		rec := model.ExerciseRecord{ExerciseID: id}
		var bestE1RM float64
		for i := range sets {
			p := sets[i]
			if rec.MaxWeight == nil || p.Weight > *rec.MaxWeight ||
				(p.Weight == *rec.MaxWeight && rec.MaxWeightReps != nil && p.Reps > *rec.MaxWeightReps) {
				w, r, d := p.Weight, p.Reps, p.Date
				rec.MaxWeight, rec.MaxWeightReps, rec.MaxWeightDate = &w, &r, &d
			}
			if e := estimate1RM(p.Weight, p.Reps); rec.BestE1RM == nil || e > bestE1RM {
				bestE1RM = e
				w, r, d := p.Weight, p.Reps, p.Date
				rec.BestE1RM, rec.E1RMWeight, rec.E1RMReps, rec.E1RMDate = &bestE1RM, &w, &r, &d
			}
		}
		records = append(records, rec)
	}
	return records
}

// validateSetLogs enforces struct rules plus the invariant that a completed set
// records what was done (reps or a cardio duration). It also cleans, in place,
// the name and category of each set of an exercise added during the workout,
// so the stored snapshot and the superset check below use one spelling.
func (s *logService) validateSetLogs(reqs []model.CreateSetLogRequest) error {
	added := map[addedSetKey]bool{}
	for i := range reqs {
		sl := &reqs[i]
		if err := s.validator.Struct(*sl); err != nil {
			return &model.ValidationError{Message: "invalid set log data", Field: "set_logs"}
		}
		if sl.Completed && sl.ActualReps == nil && sl.DurationSeconds == nil {
			return &model.ValidationError{Message: "a completed set must record actual_reps or duration_seconds", Field: "set_logs"}
		}
		if sl.ExerciseID != nil {
			continue
		}
		if err := cleanAddedExercise(sl); err != nil {
			return err
		}
		key := addedSetKey{name: strings.ToLower(sl.ExerciseName), setIndex: sl.SetIndex}
		if added[key] {
			return &model.ValidationError{Message: "an added exercise cannot repeat a set_index", Field: "set_logs"}
		}
		added[key] = true
	}
	// A group belongs to the exercise, so its sets cannot disagree.
	groups := map[string]*int{}
	for _, sl := range reqs {
		exercise := setLogExercise(sl)
		group, known := groups[exercise]
		if !known {
			groups[exercise] = sl.SupersetGroup
			continue
		}
		if (group == nil) != (sl.SupersetGroup == nil) || (group != nil && *group != *sl.SupersetGroup) {
			return &model.ValidationError{Message: "every set of an exercise must carry the same superset_group", Field: "set_logs"}
		}
	}
	return nil
}

// addedSetKey names one set of an added exercise: its name without case and
// its place in the exercise.
type addedSetKey struct {
	name     string
	setIndex int
}

// setLogExercise is the identity the sets of one exercise share: the saved
// exercise id, or the name of an added exercise without case.
func setLogExercise(sl model.CreateSetLogRequest) string {
	if sl.ExerciseID != nil {
		return sl.ExerciseID.String()
	}
	return "name:" + strings.ToLower(sl.ExerciseName)
}

// cleanAddedExercise checks the snapshot a set of an added exercise carries
// and stores the cleaned values back: the name trimmed with runs of
// whitespace collapsed, the category trimmed.
func cleanAddedExercise(sl *model.CreateSetLogRequest) error {
	name := strings.Join(strings.Fields(sl.ExerciseName), " ")
	if name == "" {
		return &model.ValidationError{Message: "a set needs exercise_id or exercise_name", Field: "set_logs"}
	}
	if utf8.RuneCountInString(name) > model.MaxAddedExerciseNameLength {
		return &model.ValidationError{Message: "exercise_name must be at most 120 characters", Field: "set_logs"}
	}
	category := strings.TrimSpace(sl.ExerciseCategory)
	if category == "rest" || !model.IsValidTypeID(category) {
		return &model.ValidationError{Message: "exercise_category must be a workout type other than rest", Field: "set_logs"}
	}
	if sl.ExerciseModality != "strength" && sl.ExerciseModality != "cardio" {
		return &model.ValidationError{Message: "exercise_modality must be strength or cardio", Field: "set_logs"}
	}
	sl.ExerciseName, sl.ExerciseCategory = name, category
	return nil
}

func toSetLogs(reqs []model.CreateSetLogRequest) []model.SetLog {
	if reqs == nil {
		return []model.SetLog{}
	}
	sets := make([]model.SetLog, len(reqs))
	for i, r := range reqs {
		sets[i] = model.SetLog{
			ExerciseID:      r.ExerciseID,
			SetIndex:        r.SetIndex,
			TargetReps:      r.TargetReps,
			TargetWeight:    r.TargetWeight,
			ActualReps:      r.ActualReps,
			ActualWeight:    r.ActualWeight,
			DurationSeconds: r.DurationSeconds,
			Completed:       r.Completed,
			SupersetGroup:   r.SupersetGroup,
		}
		// A saved exercise's snapshot is read from the exercise when the set
		// is stored; only an added exercise brings its own.
		if r.ExerciseID == nil {
			sets[i].ExerciseName = r.ExerciseName
			sets[i].ExerciseCategory = r.ExerciseCategory
			sets[i].ExerciseModality = r.ExerciseModality
		}
	}
	return sets
}

func toOverrides(reqs []model.CreateOverrideRequest) []model.ExerciseOverride {
	if reqs == nil {
		return []model.ExerciseOverride{}
	}
	overrides := make([]model.ExerciseOverride, len(reqs))
	for i, r := range reqs {
		overrides[i] = model.ExerciseOverride{
			ExerciseID:   r.ExerciseID,
			ActualSets:   r.ActualSets,
			ActualReps:   r.ActualReps,
			ActualWeight: r.ActualWeight,
			Notes:        r.Notes,
			Skipped:      r.Skipped,
		}
	}
	return overrides
}
