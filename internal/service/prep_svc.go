package service

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/gym-pulse/gym-pulse-api/internal/dao"
	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// PrepService keeps an athlete's prep list: batches of their saved meals to
// cook, what to buy for them, and portions left as they log. It validates
// what the request alone can show; the DAO transaction does the rest under
// the athlete's nutrition lock. See docs/CONTRACTS.md "Meal prep".
type PrepService interface {
	ListPrep(ctx context.Context, userID uuid.UUID) (*model.PrepList, error)
	AddBatch(ctx context.Context, userID uuid.UUID, req model.AddPrepBatchRequest) (*model.PrepBatch, model.PrepOutcome, error)
	ChangeBatch(ctx context.Context, userID, id uuid.UUID, req model.ChangePrepBatchRequest) (*model.PrepBatch, model.PrepOutcome, error)
	RemoveBatch(ctx context.Context, userID, id uuid.UUID, expectedRevision int64, operationKey string) (model.PrepOutcome, error)
	LogPortion(ctx context.Context, userID uuid.UUID, date string, req model.LogPrepRequest) (*model.PrepLogged, model.PrepOutcome, error)
}

// PrepDraftOffers says what prep drafts an athlete can ask for today.
type PrepDraftOffers interface {
	Offer(ctx context.Context, userID uuid.UUID) (model.PrepDraftsOffer, error)
}

type prepService struct {
	prep     dao.PrepDAO
	profiles dao.TrainingProfileDAO
	drafts   PrepDraftOffers // nil on a server that builds no drafts
	now      func() time.Time
}

// NewPrepService wires the prep list. drafts is nil on a server that builds
// no drafts; the list then says drafts are not offered.
func NewPrepService(prep dao.PrepDAO, profiles dao.TrainingProfileDAO, drafts PrepDraftOffers) PrepService {
	return &prepService{prep: prep, profiles: profiles, drafts: drafts, now: time.Now}
}

func (s *prepService) ListPrep(ctx context.Context, userID uuid.UUID) (*model.PrepList, error) {
	open, finished, err := s.prep.ListPrep(ctx, userID)
	if err != nil {
		return nil, err
	}
	list := model.NewPrepList(open, finished)
	if s.drafts == nil {
		// Drafts stays the zero value: this server builds none.
		return list, nil
	}
	if list.Drafts, err = s.drafts.Offer(ctx, userID); err != nil {
		return nil, err
	}
	return list, nil
}

func (s *prepService) AddBatch(ctx context.Context, userID uuid.UUID, req model.AddPrepBatchRequest) (*model.PrepBatch, model.PrepOutcome, error) {
	req.OperationKey = strings.TrimSpace(req.OperationKey)
	if err := validateNutritionOperationKey(req.OperationKey); err != nil {
		return nil, model.PrepBatchAdded, err
	}
	if req.Meal == nil || req.Meal.ID == uuid.Nil {
		return nil, model.PrepBatchAdded, &model.ValidationError{Message: "meal is required", Field: "meal"}
	}
	if req.Portions < 1 || req.Portions > model.MaxPrepPortions {
		return nil, model.PrepBatchAdded, &model.ValidationError{Message: "portions must be between 1 and 30", Field: "portions"}
	}
	note, err := normalizePrepNote(req.Note)
	if err != nil {
		return nil, model.PrepBatchAdded, err
	}
	req.Note = note
	hash, err := hashPayload(req)
	if err != nil {
		return nil, model.PrepBatchAdded, err
	}
	return s.prep.AddBatch(ctx, userID, req.Meal.ID, req.Portions, req.Note, req.OperationKey, hash)
}

func (s *prepService) ChangeBatch(ctx context.Context, userID, id uuid.UUID, req model.ChangePrepBatchRequest) (*model.PrepBatch, model.PrepOutcome, error) {
	req.OperationKey = strings.TrimSpace(req.OperationKey)
	if err := validateNutritionOperationKey(req.OperationKey); err != nil {
		return nil, model.PrepBatchChanged, err
	}
	if req.ExpectedRevision == nil || *req.ExpectedRevision < 1 {
		return nil, model.PrepBatchChanged, &model.ValidationError{Message: "expected_revision must be 1 or greater", Field: "expected_revision"}
	}
	if req.Cooked == nil && req.Portions == nil && req.PortionsLeft == nil && !req.Note.Present {
		return nil, model.PrepBatchChanged, &model.ValidationError{Message: "send at least one of cooked, portions, portions_left, or note", Field: "cooked"}
	}
	// The ranges that do not depend on the batch are refused here; whether a
	// field fits the batch's state is decided under its row lock.
	if req.Portions != nil && (*req.Portions < 1 || *req.Portions > model.MaxPrepPortions) {
		return nil, model.PrepBatchChanged, &model.ValidationError{Message: "portions must be between 1 and 30", Field: "portions"}
	}
	if req.PortionsLeft != nil && (*req.PortionsLeft < 0 || *req.PortionsLeft > model.MaxPrepPortions) {
		return nil, model.PrepBatchChanged, &model.ValidationError{Message: "portions_left must be between 0 and the batch's portions", Field: "portions_left"}
	}
	if req.Note.Present {
		note, err := normalizePrepNote(req.Note.Value)
		if err != nil {
			return nil, model.PrepBatchChanged, err
		}
		req.Note.Value = note
	}
	// A note that is absent and a note that is null are different requests,
	// so the hash names presence too.
	hash, err := hashPayload(struct {
		ID          uuid.UUID
		Request     model.ChangePrepBatchRequest
		NotePresent bool
	}{id, req, req.Note.Present})
	if err != nil {
		return nil, model.PrepBatchChanged, err
	}
	return s.prep.ChangeBatch(ctx, userID, id, req, req.OperationKey, hash)
}

func (s *prepService) RemoveBatch(ctx context.Context, userID, id uuid.UUID, expectedRevision int64, operationKey string) (model.PrepOutcome, error) {
	operationKey = strings.TrimSpace(operationKey)
	if err := validateNutritionOperationKey(operationKey); err != nil {
		return model.PrepBatchRemoved, err
	}
	if expectedRevision < 1 {
		return model.PrepBatchRemoved, &model.ValidationError{Message: "expected_revision must be 1 or greater", Field: "expected_revision"}
	}
	hash, err := hashPayload(struct {
		ID               uuid.UUID
		ExpectedRevision int64
	}{id, expectedRevision})
	if err != nil {
		return model.PrepBatchRemoved, err
	}
	return s.prep.RemoveBatch(ctx, userID, id, expectedRevision, operationKey, hash)
}

func (s *prepService) LogPortion(ctx context.Context, userID uuid.UUID, date string, req model.LogPrepRequest) (*model.PrepLogged, model.PrepOutcome, error) {
	today, err := localTodayFromProfile(ctx, s.profiles, userID, s.now())
	if err != nil {
		return nil, model.PrepPortionLog, err
	}
	req.OperationKey = strings.TrimSpace(req.OperationKey)
	if err := validateNutritionDate(date, today, "date"); err != nil {
		return nil, model.PrepPortionLog, err
	}
	if err := validateNutritionOperationKey(req.OperationKey); err != nil {
		return nil, model.PrepPortionLog, err
	}
	if req.Batch == nil || req.Batch.ID == uuid.Nil {
		return nil, model.PrepPortionLog, &model.ValidationError{Message: "batch is required", Field: "batch"}
	}
	if err := validateMealSection(req.Section); err != nil {
		return nil, model.PrepPortionLog, err
	}
	hash, err := hashPayload(struct {
		Date    string
		Request model.LogPrepRequest
	}{date, req})
	if err != nil {
		return nil, model.PrepPortionLog, err
	}
	loggedAt := s.now()
	if req.LoggedAt != nil {
		loggedAt = *req.LoggedAt
	}
	return s.prep.LogPortion(ctx, userID, req.Batch.ID, date, req.Section, loggedAt, req.OperationKey, hash)
}

// normalizePrepNote trims a note. Blank means no note; more than 600
// characters is refused.
func normalizePrepNote(note *string) (*string, error) {
	if note == nil {
		return nil, nil //nolint:nilnil // no note is a value, not an error
	}
	trimmed := strings.TrimSpace(*note)
	if trimmed == "" {
		return nil, nil //nolint:nilnil // a blank note is no note
	}
	if utf8.RuneCountInString(trimmed) > model.MaxPrepNoteLength {
		return nil, &model.ValidationError{Message: "note must be at most 600 characters", Field: "note"}
	}
	return &trimmed, nil
}
