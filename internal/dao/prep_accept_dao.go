package dao

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

const prepDraftAcceptScope = "prep-drafts/accept"

// maxPrepDraftNameTries bounds the search for a free meal name: the name
// itself, then "name 2" up to "name 99".
const maxPrepDraftNameTries = 99

// PrepAcceptDAO saves an accepted prep draft: one saved meal and one batch
// to cook for each meal, inside one transaction under the athlete's
// nutrition lock, recorded once in the idempotency ledger. Any refusal
// leaves nothing stored.
type PrepAcceptDAO interface {
	AcceptDraft(ctx context.Context, userID uuid.UUID, meals []model.AcceptPrepDraftMeal, operationKey, requestHash string) (*model.AcceptedPrepDraft, error)
}

type prepAcceptDAO struct{ pool *pgxpool.Pool }

func NewPrepAcceptDAO(pool *pgxpool.Pool) PrepAcceptDAO {
	return &prepAcceptDAO{pool: pool}
}

func (r *prepAcceptDAO) AcceptDraft(ctx context.Context, userID uuid.UUID, meals []model.AcceptPrepDraftMeal, operationKey, requestHash string) (*model.AcceptedPrepDraft, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("beginning prep draft accept: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, nutritionLockNamespace, userID); err != nil {
		return nil, err
	}
	var replay model.AcceptedPrepDraft
	if found, err := findIdempotency(ctx, tx, userID, prepDraftAcceptScope, operationKey, requestHash, &replay); err != nil {
		return nil, err
	} else if found {
		return &replay, nil
	}
	// Both limits are judged for the whole draft before anything is written,
	// so a draft that does not fit is refused as one.
	var mealCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM saved_meals WHERE user_id=$1`, userID).Scan(&mealCount); err != nil {
		return nil, fmt.Errorf("counting saved meals: %w", err)
	}
	if mealCount+len(meals) > model.MaxSavedMeals {
		return nil, &model.SavedMealLimitError{Limit: model.MaxSavedMeals}
	}
	var openBatches int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM prep_batches WHERE user_id=$1 AND finished_at IS NULL`, userID).Scan(&openBatches); err != nil {
		return nil, fmt.Errorf("counting open prep batches: %w", err)
	}
	if openBatches+len(meals) > model.MaxOpenPrepBatches {
		return nil, &model.PrepBatchLimitError{Limit: model.MaxOpenPrepBatches}
	}

	accepted := &model.AcceptedPrepDraft{Meals: make([]model.SavedMeal, 0, len(meals)), Batches: make([]model.PrepBatch, 0, len(meals))}
	for position, input := range meals {
		meal, batch, err := acceptPrepDraftMeal(ctx, tx, userID, input)
		if err != nil {
			return nil, prepDraftMealError(position, err)
		}
		accepted.Meals = append(accepted.Meals, *meal)
		accepted.Batches = append(accepted.Batches, *batch)
	}
	record := model.IdempotencyRecord{Scope: prepDraftAcceptScope, OperationKey: operationKey, RequestHash: requestHash, ResponseStatus: 201, ResourceType: "prep_draft"}
	if err := insertIdempotency(ctx, tx, userID, record, accepted); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("committing prep draft accept: %w", err)
	}
	return accepted, nil
}

// acceptPrepDraftMeal saves one meal under a free name and adds its batch.
// The batch copies the meal's items exactly as adding a batch from a saved
// meal does.
func acceptPrepDraftMeal(ctx context.Context, tx pgx.Tx, userID uuid.UUID, input model.AcceptPrepDraftMeal) (*model.SavedMeal, *model.PrepBatch, error) {
	name, err := freeSavedMealName(ctx, tx, userID, input.Name)
	if err != nil {
		return nil, nil, err
	}
	// An archived own food cannot start a new meal.
	items, err := resolveMealItems(ctx, tx, userID, input.Items, nil)
	if err != nil {
		return nil, nil, err
	}
	var meal model.SavedMeal
	err = scanSavedMeal(tx.QueryRow(ctx, `
		INSERT INTO saved_meals AS m (id, user_id, name, section)
		VALUES ($1,$2,$3,$4)
		RETURNING `+savedMealColumns, uuid.New(), userID, name, input.Section), &meal)
	if err != nil {
		return nil, nil, savedMealWriteError("inserting saved meal", err)
	}
	if err := insertSavedItems(ctx, tx, userID, meal.ID, items); err != nil {
		return nil, nil, err
	}
	setMealItems(&meal, items)

	var batch model.PrepBatch
	err = scanPrepBatch(tx.QueryRow(ctx, `
		INSERT INTO prep_batches AS b (id, user_id, source_meal_id, name, section, portions, portions_left, note)
		VALUES ($1,$2,$3,$4,$5,$6,$6,$7)
		RETURNING `+prepBatchColumns, uuid.New(), userID, meal.ID, meal.Name, meal.Section, input.Portions, input.Note), &batch)
	if err != nil {
		return nil, nil, fmt.Errorf("inserting prep batch: %w", err)
	}
	// Both sides are matched by owner, so nothing can be copied across athletes.
	if _, err := tx.Exec(ctx, `
		INSERT INTO prep_batch_items (id, batch_id, position, catalog_food_id, user_food_id, serving_label, serving_g, amount)
		SELECT gen_random_uuid(), b.id, i.position, i.catalog_food_id, i.user_food_id, i.serving_label, i.serving_g, i.amount
		FROM saved_meal_items i
		JOIN saved_meals m ON m.id = i.meal_id
		JOIN prep_batches b ON b.id = $3 AND b.user_id = m.user_id
		WHERE m.user_id=$1 AND m.id=$2`, userID, meal.ID, batch.ID); err != nil {
		return nil, nil, fmt.Errorf("copying meal items to prep batch: %w", err)
	}
	if err := loadPrepItems(ctx, tx, userID, &batch); err != nil {
		return nil, nil, err
	}
	return &meal, &batch, nil
}

// freeSavedMealName returns name when no saved meal of the athlete has it,
// compared without case as the name index does, and otherwise the first of
// "name 2", "name 3", ... that is free. The name is shortened where the
// number would take it past the limit. Meals saved earlier in the same
// transaction count as taken.
func freeSavedMealName(ctx context.Context, tx pgx.Tx, userID uuid.UUID, name string) (string, error) {
	for n := 1; n <= maxPrepDraftNameTries; n++ {
		candidate := numberedMealName(name, n)
		var taken bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM saved_meals
				WHERE user_id=$1 AND lower(name)=lower($2))`, userID, candidate).Scan(&taken); err != nil {
			return "", fmt.Errorf("checking saved meal name: %w", err)
		}
		if !taken {
			return candidate, nil
		}
	}
	return "", savedMealNameTaken()
}

// numberedMealName is name for n = 1 and "name n" after that, kept within
// the saved-meal name limit by shortening the name, never the number.
func numberedMealName(name string, n int) string {
	if n <= 1 {
		return name
	}
	suffix := " " + strconv.Itoa(n)
	runes := []rune(name)
	if room := model.MaxSavedMealNameLength - utf8.RuneCountInString(suffix); len(runes) > room {
		runes = runes[:room]
	}
	for len(runes) > 0 && runes[len(runes)-1] == ' ' {
		runes = runes[:len(runes)-1]
	}
	return string(runes) + suffix
}

// prepDraftMealError names the meal a refusal belongs to. A fault in one
// item keeps its index; every validation fault is reported under the meals
// field.
func prepDraftMealError(position int, err error) error {
	var validation *model.ValidationError
	if errors.As(err, &validation) {
		return &model.ValidationError{Message: validation.Message, Field: "meals", Meal: &position, Index: validation.Index}
	}
	return err
}
