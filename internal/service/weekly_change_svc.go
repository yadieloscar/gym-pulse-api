package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// WeeklyChangeService stores and applies the changes an athlete accepts for a
// week. The client proposes them; no rule and no reason lives here. See
// docs/CONTRACTS.md "Weekly changes".
type WeeklyChangeService interface {
	// List returns the answers of weeks that start within from..to. kinds is
	// the comma-separated kinds to read; empty reads lifts only, so a client
	// older than contract 1.29.0 never receives a kind it cannot read.
	List(ctx context.Context, userID uuid.UUID, from, to, kinds string) (*model.WeeklyChangesResponse, error)
	// Answer applies the accepted changes and remembers the skipped ones, all
	// or nothing. The week must be the athlete's current or next one.
	Answer(ctx context.Context, userID uuid.UUID, req model.AnswerWeeklyChangesRequest) (*model.WeeklyChangesResponse, error)
	// Undo takes one answer back while its week is running.
	Undo(ctx context.Context, userID, changeID uuid.UUID, req model.UndoWeeklyChangeRequest) (*model.WeeklyChange, error)
}

type weeklyChangeService struct {
	changes   dao.WeeklyChangeDAO
	validator *validator.Validate
	now       func() time.Time
}

// NewWeeklyChangeService returns a WeeklyChangeService.
func NewWeeklyChangeService(changes dao.WeeklyChangeDAO, v *validator.Validate) WeeklyChangeService {
	return &weeklyChangeService{changes: changes, validator: v, now: time.Now}
}

func (s *weeklyChangeService) List(ctx context.Context, userID uuid.UUID, from, to, kinds string) (*model.WeeklyChangesResponse, error) {
	wanted := []string{model.WeeklyChangeKindLiftTarget}
	if kinds != "" {
		wanted = strings.Split(kinds, ",")
		for _, kind := range wanted {
			if !slices.Contains(model.WeeklyChangeKinds, kind) {
				return nil, &model.ValidationError{Message: "kinds must be a comma-separated list of lift_target and lighter_week", Field: "kinds"}
			}
		}
	}
	fromDate, err := model.ParseDate(from)
	if err != nil {
		return nil, &model.ValidationError{Message: "from must be YYYY-MM-DD", Field: "from"}
	}
	toDate, err := model.ParseDate(to)
	if err != nil {
		return nil, &model.ValidationError{Message: "to must be YYYY-MM-DD", Field: "to"}
	}
	if toDate.Before(fromDate) {
		return nil, &model.ValidationError{Message: "to must not be before " + from, Field: "to"}
	}
	if toDate.After(fromDate.AddDate(0, 0, model.MaxWeeklyChangesRangeDays-1)) {
		return nil, &model.ValidationError{Message: fmt.Sprintf("date range must not exceed %d inclusive days", model.MaxWeeklyChangesRangeDays), Field: "range"}
	}
	changes, err := s.changes.List(ctx, userID, from, to, wanted)
	if err != nil {
		return nil, err
	}
	return &model.WeeklyChangesResponse{WeeklyChanges: changes, Kinds: model.WeeklyChangeKinds}, nil
}

func (s *weeklyChangeService) Answer(ctx context.Context, userID uuid.UUID, req model.AnswerWeeklyChangesRequest) (*model.WeeklyChangesResponse, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	week, err := model.ParseDate(req.WeekStart)
	if err != nil {
		return nil, &model.ValidationError{Message: "week_start must be YYYY-MM-DD", Field: "week_start"}
	}
	timezone, err := s.changes.Timezone(ctx, userID)
	if err != nil {
		return nil, err
	}
	current, err := currentMonday(timezone, s.now())
	if err != nil {
		return nil, err
	}
	if !week.Equal(current) && !week.Equal(current.AddDate(0, 0, 7)) {
		return nil, &model.ValidationError{Message: "week_start must be the Monday of the current or the next week", Field: "week_start"}
	}
	hash, err := hashPayload(req)
	if err != nil {
		return nil, err
	}
	return s.changes.Answer(ctx, userID, req, s.now(), model.IdempotencyRecord{
		Scope: "weekly-changes/answer", OperationKey: req.OperationKey, RequestHash: hash,
		ResponseStatus: 201, ResourceType: "weekly_changes",
	})
}

func (s *weeklyChangeService) Undo(ctx context.Context, userID, changeID uuid.UUID, req model.UndoWeeklyChangeRequest) (*model.WeeklyChange, error) {
	if err := s.validator.Struct(req); err != nil {
		return nil, &model.ValidationError{Message: "operation_key and expected_revision are required", Field: "body"}
	}
	hash, err := hashPayload(struct {
		ChangeID uuid.UUID
		Request  model.UndoWeeklyChangeRequest
	}{changeID, req})
	if err != nil {
		return nil, err
	}
	return s.changes.Undo(ctx, userID, changeID, req.ExpectedRevision, s.now(), model.IdempotencyRecord{
		Scope: "weekly-changes/undo", OperationKey: req.OperationKey, RequestHash: hash,
		ResponseStatus: 200, ResourceType: "weekly_change",
	})
}
