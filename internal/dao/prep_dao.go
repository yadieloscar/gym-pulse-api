package dao

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/gym-pulse/gym-pulse-api/internal/model"
)

// PrepDAO owns an athlete's prep batches and their items. Every write runs
// under the athlete's nutrition: advisory lock, the lock saved meals, food
// entries, and day saves take, so logging a portion can insert entries,
// rewrite the day as their sum, and move the batch's count in one
// transaction. Locks are always taken in the order advisory lock, batch row,
// day row.
type PrepDAO interface {
	// ListPrep returns the batches that are not finished, oldest first, and
	// the most recently finished ones, newest first.
	ListPrep(ctx context.Context, userID uuid.UUID) (open, finished []model.PrepBatch, err error)
	AddBatch(ctx context.Context, userID, mealID uuid.UUID, portions int, note *string, operationKey, requestHash string) (*model.PrepBatch, model.PrepOutcome, error)
	ChangeBatch(ctx context.Context, userID, batchID uuid.UUID, req model.ChangePrepBatchRequest, operationKey, requestHash string) (*model.PrepBatch, model.PrepOutcome, error)
	RemoveBatch(ctx context.Context, userID, batchID uuid.UUID, expectedRevision int64, operationKey, requestHash string) (model.PrepOutcome, error)
	LogPortion(ctx context.Context, userID, batchID uuid.UUID, date string, section *model.MealSection, loggedAt time.Time, operationKey, requestHash string) (*model.PrepLogged, model.PrepOutcome, error)
}

type prepDAO struct {
	pool *pgxpool.Pool
}

func NewPrepDAO(pool *pgxpool.Pool) PrepDAO {
	return &prepDAO{pool: pool}
}

const (
	prepBatchAddScope    = "prep-batches/post"
	prepBatchChangeScope = "prep-batches/put"
	prepBatchRemoveScope = "prep-batches/delete"
	prepBatchLogScope    = "prep-batches/log"

	prepBatchColumns = `b.id, b.name, b.section, b.portions, b.portions_left, b.cooked_at, b.finished_at, b.note, b.source_meal_id, b.revision, b.created_at, b.updated_at`
)

// prepLedger stores the outcome and the full body so a verbatim retry
// replays the original status and response.
type prepLedger struct {
	Outcome model.PrepOutcome `json:"outcome"`
	Batch   *model.PrepBatch  `json:"batch,omitempty"`
	Logged  *model.PrepLogged `json:"logged,omitempty"`
}

// ListPrep reads the batches, their items, and the items' foods inside one
// read-only repeatable-read transaction, so a batch changed mid-read appears
// whole as it was or whole as it became.
func (r *prepDAO) ListPrep(ctx context.Context, userID uuid.UUID) ([]model.PrepBatch, []model.PrepBatch, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, nil, fmt.Errorf("beginning prep list: %w", err)
	}
	defer tx.Rollback(ctx)
	open, err := queryPrepBatches(ctx, tx, `SELECT `+prepBatchColumns+` FROM prep_batches b
		WHERE b.user_id=$1 AND b.finished_at IS NULL
		ORDER BY b.created_at, b.id`, userID)
	if err != nil {
		return nil, nil, err
	}
	finished, err := queryPrepBatches(ctx, tx, `SELECT `+prepBatchColumns+` FROM prep_batches b
		WHERE b.user_id=$1 AND b.finished_at IS NOT NULL
		ORDER BY b.finished_at DESC, b.id
		LIMIT $2`, userID, model.FinishedPrepBatchesShown)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]uuid.UUID, 0, len(open)+len(finished))
	for _, batch := range open {
		ids = append(ids, batch.ID)
	}
	for _, batch := range finished {
		ids = append(ids, batch.ID)
	}
	if len(ids) == 0 {
		return open, finished, nil
	}
	stored, err := readPrepItems(ctx, tx, userID, ids)
	if err != nil {
		return nil, nil, err
	}
	foods, err := listFoodsByIDs(ctx, tx, userID, itemFoodIDs(stored))
	if err != nil {
		return nil, nil, err
	}
	byBatch := make(map[uuid.UUID][]model.SavedMealItem, len(ids))
	for _, row := range stored {
		byBatch[row.mealID] = append(byBatch[row.mealID], storedMealItem(foods, row.input))
	}
	for i := range open {
		open[i].SetItems(byBatch[open[i].ID])
	}
	for i := range finished {
		finished[i].SetItems(byBatch[finished[i].ID])
	}
	return open, finished, nil
}

// AddBatch copies a saved meal's name, heading, and items into a new batch
// that is still to cook. The meal is read by owner, so a batch can never
// hold another athlete's meal or private food.
func (r *prepDAO) AddBatch(ctx context.Context, userID, mealID uuid.UUID, portions int, note *string, operationKey, requestHash string) (*model.PrepBatch, model.PrepOutcome, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, model.PrepBatchAdded, fmt.Errorf("beginning prep batch add: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, nutritionLockNamespace, userID); err != nil {
		return nil, model.PrepBatchAdded, err
	}
	var replay prepLedger
	if found, err := findIdempotency(ctx, tx, userID, prepBatchAddScope, operationKey, requestHash, &replay); err != nil {
		return nil, model.PrepBatchAdded, err
	} else if found {
		return replay.Batch, replay.Outcome, nil
	}
	var name string
	var section *model.MealSection
	err = tx.QueryRow(ctx, `SELECT name, section FROM saved_meals
		WHERE user_id=$1 AND id=$2
		FOR SHARE`, userID, mealID).Scan(&name, &section)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.PrepBatchAdded, &model.NotFoundError{Message: "saved meal not found"}
	}
	if err != nil {
		return nil, model.PrepBatchAdded, fmt.Errorf("locking saved meal for prep: %w", err)
	}
	if err := checkOpenPrepBatches(ctx, tx, userID); err != nil {
		return nil, model.PrepBatchAdded, err
	}
	var batch model.PrepBatch
	err = scanPrepBatch(tx.QueryRow(ctx, `
		INSERT INTO prep_batches AS b (id, user_id, source_meal_id, name, section, portions, portions_left, note)
		VALUES ($1,$2,$3,$4,$5,$6,$6,$7)
		RETURNING `+prepBatchColumns, uuid.New(), userID, mealID, name, section, portions, note), &batch)
	if err != nil {
		return nil, model.PrepBatchAdded, fmt.Errorf("inserting prep batch: %w", err)
	}
	// One statement copies the meal's items as they are now. Both sides are
	// matched by owner, so nothing can be copied across athletes.
	tag, err := tx.Exec(ctx, `
		INSERT INTO prep_batch_items (id, batch_id, position, catalog_food_id, user_food_id, serving_label, serving_g, amount)
		SELECT gen_random_uuid(), b.id, i.position, i.catalog_food_id, i.user_food_id, i.serving_label, i.serving_g, i.amount
		FROM saved_meal_items i
		JOIN saved_meals m ON m.id = i.meal_id
		JOIN prep_batches b ON b.id = $3 AND b.user_id = m.user_id
		WHERE m.user_id=$1 AND m.id=$2`, userID, mealID, batch.ID)
	if err != nil {
		return nil, model.PrepBatchAdded, fmt.Errorf("copying meal items to prep batch: %w", err)
	}
	if tag.RowsAffected() < 1 {
		return nil, model.PrepBatchAdded, &model.ValidationError{Message: "the saved meal has no foods", Field: "meal"}
	}
	if err := loadPrepItems(ctx, tx, userID, &batch); err != nil {
		return nil, model.PrepBatchAdded, err
	}
	if err := insertIdempotency(ctx, tx, userID, prepRecord(prepBatchAddScope, operationKey, requestHash, 201, &batch), prepLedger{Outcome: model.PrepBatchAdded, Batch: &batch}); err != nil {
		return nil, model.PrepBatchAdded, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, model.PrepBatchAdded, fmt.Errorf("committing prep batch add: %w", err)
	}
	return &batch, model.PrepBatchAdded, nil
}

// ChangeBatch applies the fields the request carries, in the documented
// order, under the batch's revision.
func (r *prepDAO) ChangeBatch(ctx context.Context, userID, batchID uuid.UUID, req model.ChangePrepBatchRequest, operationKey, requestHash string) (*model.PrepBatch, model.PrepOutcome, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, model.PrepBatchChanged, fmt.Errorf("beginning prep batch change: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, nutritionLockNamespace, userID); err != nil {
		return nil, model.PrepBatchChanged, err
	}
	var replay prepLedger
	if found, err := findIdempotency(ctx, tx, userID, prepBatchChangeScope, operationKey, requestHash, &replay); err != nil {
		return nil, model.PrepBatchChanged, err
	} else if found {
		return replay.Batch, replay.Outcome, nil
	}
	existing, err := lockPrepBatch(ctx, tx, userID, batchID)
	if err != nil {
		return nil, model.PrepBatchChanged, err
	}
	if req.ExpectedRevision == nil || *req.ExpectedRevision != existing.Revision {
		return nil, model.PrepBatchChanged, revisionConflict(req.ExpectedRevision, existing.Revision, existing)
	}
	change, err := model.ApplyPrepBatchChange(existing, req)
	if err != nil {
		return nil, model.PrepBatchChanged, err
	}
	// A finished batch that gets portions back is open again and counts
	// against the limit like a new one.
	if change.Reopens {
		if err := checkOpenPrepBatches(ctx, tx, userID); err != nil {
			return nil, model.PrepBatchChanged, err
		}
	}
	var batch model.PrepBatch
	err = scanPrepBatch(tx.QueryRow(ctx, `
		UPDATE prep_batches AS b
		SET portions=$3, portions_left=$4,
			cooked_at=CASE WHEN $5 THEN COALESCE(b.cooked_at, now()) END,
			finished_at=CASE WHEN $6 THEN COALESCE(b.finished_at, now()) END,
			note=$7, revision=revision+1, updated_at=now()
		WHERE b.user_id=$1 AND b.id=$2
		RETURNING `+prepBatchColumns, userID, batchID, change.Portions, change.PortionsLeft, change.Cooked, change.Finished, change.Note), &batch)
	if err != nil {
		return nil, model.PrepBatchChanged, fmt.Errorf("updating prep batch: %w", err)
	}
	batch.SetItems(existing.PortionItems())
	if err := insertIdempotency(ctx, tx, userID, prepRecord(prepBatchChangeScope, operationKey, requestHash, 200, &batch), prepLedger{Outcome: model.PrepBatchChanged, Batch: &batch}); err != nil {
		return nil, model.PrepBatchChanged, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, model.PrepBatchChanged, fmt.Errorf("committing prep batch change: %w", err)
	}
	return &batch, model.PrepBatchChanged, nil
}

func (r *prepDAO) RemoveBatch(ctx context.Context, userID, batchID uuid.UUID, expectedRevision int64, operationKey, requestHash string) (model.PrepOutcome, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return model.PrepBatchRemoved, fmt.Errorf("beginning prep batch remove: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, nutritionLockNamespace, userID); err != nil {
		return model.PrepBatchRemoved, err
	}
	var replay prepLedger
	if found, err := findIdempotency(ctx, tx, userID, prepBatchRemoveScope, operationKey, requestHash, &replay); err != nil {
		return model.PrepBatchRemoved, err
	} else if found {
		return replay.Outcome, nil
	}
	existing, err := lockPrepBatch(ctx, tx, userID, batchID)
	if err != nil {
		return model.PrepBatchRemoved, err
	}
	if expectedRevision != existing.Revision {
		return model.PrepBatchRemoved, revisionConflict(&expectedRevision, existing.Revision, existing)
	}
	// Items cascade. Food entries never reference a batch, so every day a
	// portion was logged to is untouched.
	if _, err := tx.Exec(ctx, `DELETE FROM prep_batches WHERE user_id=$1 AND id=$2`, userID, batchID); err != nil {
		return model.PrepBatchRemoved, fmt.Errorf("deleting prep batch: %w", err)
	}
	if err := insertIdempotency(ctx, tx, userID, prepRecord(prepBatchRemoveScope, operationKey, requestHash, 204, existing), prepLedger{Outcome: model.PrepBatchRemoved}); err != nil {
		return model.PrepBatchRemoved, err
	}
	if err := tx.Commit(ctx); err != nil {
		return model.PrepBatchRemoved, fmt.Errorf("committing prep batch remove: %w", err)
	}
	return model.PrepBatchRemoved, nil
}

// LogPortion inserts one ordinary food entry per item of the batch, rewrites
// the day as the sum of its entries, and takes one portion off the batch,
// all in one transaction: everything lands or nothing does. The count never
// goes below zero and never refuses the log, and a batch still to cook is
// marked cooked. Every entry goes under section, or under the batch's own
// heading when section is nil.
func (r *prepDAO) LogPortion(ctx context.Context, userID, batchID uuid.UUID, date string, section *model.MealSection, loggedAt time.Time, operationKey, requestHash string) (*model.PrepLogged, model.PrepOutcome, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, model.PrepPortionLog, fmt.Errorf("beginning prep portion log: %w", err)
	}
	defer tx.Rollback(ctx)
	if err := lockUserDomain(ctx, tx, nutritionLockNamespace, userID); err != nil {
		return nil, model.PrepPortionLog, err
	}
	var replay prepLedger
	if found, err := findIdempotency(ctx, tx, userID, prepBatchLogScope, operationKey, requestHash, &replay); err != nil {
		return nil, model.PrepPortionLog, err
	} else if found {
		return replay.Logged, replay.Outcome, nil
	}
	// The items come back resolved: each stored serving matched by label to
	// its food's current servings. An archived own food still logs from a
	// batch that holds it.
	existing, err := lockPrepBatch(ctx, tx, userID, batchID)
	if err != nil {
		return nil, model.PrepPortionLog, err
	}
	resolved := existing.PortionItems()
	for i, item := range resolved {
		if !item.Available {
			return nil, model.PrepPortionLog, mealItemError(i, "food facts are not available")
		}
	}
	if section == nil {
		section = existing.Section
	}
	day, err := lockNutritionDay(ctx, tx, userID, date)
	if err != nil {
		return nil, model.PrepPortionLog, err
	}
	converted, err := convertTypedTotals(ctx, tx, userID, date, day)
	if err != nil {
		return nil, model.PrepPortionLog, err
	}
	entries := make([]model.FoodEntry, 0, len(resolved))
	for i, item := range resolved {
		amount, serving := item.Amount, item.Serving
		entry := &model.FoodEntry{
			Date:       date,
			Kind:       model.FoodEntryKindFood,
			Serving:    &serving,
			Amount:     &amount,
			EnergyKcal: item.EnergyKcal,
			ProteinG:   item.ProteinG,
			CarbsG:     item.CarbsG,
			FatG:       item.FatG,
			Section:    section,
			// Entries inserted in one transaction share created_at, so a
			// microsecond step keeps the batch's order in the day list.
			LoggedAt: loggedAt.Add(time.Duration(i) * time.Microsecond),
		}
		if item.Food.Source == model.FoodSourceOwn {
			entry.UserFoodID = &item.Food.ID
		} else {
			entry.CatalogFoodID = &item.Food.ID
		}
		saved, err := insertFoodEntry(ctx, tx, userID, entry)
		if err != nil {
			return nil, model.PrepPortionLog, err
		}
		entries = append(entries, *saved)
	}
	summed, err := recomputeNutritionDay(ctx, tx, userID, date, day)
	if err != nil {
		return nil, model.PrepPortionLog, err
	}
	// Every right-hand side reads the row as it was before this statement.
	var batch model.PrepBatch
	err = scanPrepBatch(tx.QueryRow(ctx, `
		UPDATE prep_batches AS b
		SET cooked_at=COALESCE(b.cooked_at, now()),
			portions_left=GREATEST(b.portions_left - 1, 0),
			finished_at=CASE WHEN b.portions_left <= 1 THEN COALESCE(b.finished_at, now()) END,
			revision=revision+1, updated_at=now()
		WHERE b.user_id=$1 AND b.id=$2
		RETURNING `+prepBatchColumns, userID, batchID), &batch)
	if err != nil {
		return nil, model.PrepPortionLog, fmt.Errorf("taking a portion off the prep batch: %w", err)
	}
	batch.SetItems(resolved)
	response := &model.PrepLogged{Entries: entries, Day: summed, Converted: converted, Batch: &batch}
	if err := insertIdempotency(ctx, tx, userID, prepRecord(prepBatchLogScope, operationKey, requestHash, 201, &batch), prepLedger{Outcome: model.PrepPortionLog, Logged: response}); err != nil {
		return nil, model.PrepPortionLog, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, model.PrepPortionLog, fmt.Errorf("committing prep portion log: %w", err)
	}
	return response, model.PrepPortionLog, nil
}

// checkOpenPrepBatches refuses one more open batch at the limit. The
// nutrition lock makes the count exact.
func checkOpenPrepBatches(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM prep_batches WHERE user_id=$1 AND finished_at IS NULL`, userID).Scan(&count); err != nil {
		return fmt.Errorf("counting open prep batches: %w", err)
	}
	if count >= model.MaxOpenPrepBatches {
		return &model.PrepBatchLimitError{Limit: model.MaxOpenPrepBatches}
	}
	return nil
}

// lockPrepBatch locks the athlete's batch row and returns it with its items
// resolved to current food facts. Unknown and foreign ids share one
// not-found.
func lockPrepBatch(ctx context.Context, tx pgx.Tx, userID, batchID uuid.UUID) (*model.PrepBatch, error) {
	var batch model.PrepBatch
	err := scanPrepBatch(tx.QueryRow(ctx, `SELECT `+prepBatchColumns+` FROM prep_batches b
		WHERE b.user_id=$1 AND b.id=$2
		FOR UPDATE`, userID, batchID), &batch)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &model.NotFoundError{Message: "prep batch not found"}
	}
	if err != nil {
		return nil, fmt.Errorf("locking prep batch: %w", err)
	}
	if err := loadPrepItems(ctx, tx, userID, &batch); err != nil {
		return nil, err
	}
	return &batch, nil
}

// loadPrepItems reads one batch's items and their foods and attaches them.
func loadPrepItems(ctx context.Context, q querier, userID uuid.UUID, batch *model.PrepBatch) error {
	stored, err := readPrepItems(ctx, q, userID, []uuid.UUID{batch.ID})
	if err != nil {
		return err
	}
	foods, err := listFoodsByIDs(ctx, q, userID, itemFoodIDs(stored))
	if err != nil {
		return err
	}
	items := make([]model.SavedMealItem, 0, len(stored))
	for _, row := range stored {
		items = append(items, storedMealItem(foods, row.input))
	}
	batch.SetItems(items)
	return nil
}

// readPrepItems reads the stored items of the athlete's batches named by
// ids, in batch and position order. A row's mealID holds its batch id.
func readPrepItems(ctx context.Context, q querier, userID uuid.UUID, ids []uuid.UUID) ([]savedItemRow, error) {
	rows, err := q.Query(ctx, `
		SELECT i.batch_id, COALESCE(i.catalog_food_id, i.user_food_id), i.serving_label, i.serving_g, i.amount
		FROM prep_batch_items i
		JOIN prep_batches b ON b.id = i.batch_id
		WHERE b.user_id=$1 AND b.id = ANY($2)
		ORDER BY i.batch_id, i.position`, userID, ids)
	if err != nil {
		return nil, fmt.Errorf("reading prep batch items: %w", err)
	}
	defer rows.Close()
	var out []savedItemRow
	for rows.Next() {
		var row savedItemRow
		if err := rows.Scan(&row.mealID, &row.input.Food.ID, &row.input.Serving.Label, &row.input.Serving.Grams, &row.input.Amount); err != nil {
			return nil, fmt.Errorf("scanning prep batch item: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading prep batch items: %w", err)
	}
	return out, nil
}

func queryPrepBatches(ctx context.Context, q querier, sql string, args ...any) ([]model.PrepBatch, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("listing prep batches: %w", err)
	}
	defer rows.Close()
	batches := []model.PrepBatch{}
	for rows.Next() {
		var batch model.PrepBatch
		if err := scanPrepBatch(rows, &batch); err != nil {
			return nil, fmt.Errorf("scanning prep batch: %w", err)
		}
		batch.SetItems(nil)
		batches = append(batches, batch)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing prep batches: %w", err)
	}
	return batches, nil
}

func prepRecord(scope, operationKey, requestHash string, status int, batch *model.PrepBatch) model.IdempotencyRecord {
	record := model.IdempotencyRecord{Scope: scope, OperationKey: operationKey, RequestHash: requestHash, ResponseStatus: status, ResourceType: "prep_batch"}
	if batch != nil {
		record.ResourceID = &batch.ID
		record.ResourceRevision = &batch.Revision
	}
	return record
}

func scanPrepBatch(row rowScanner, batch *model.PrepBatch) error {
	return row.Scan(&batch.ID, &batch.Name, &batch.Section, &batch.Portions, &batch.PortionsLeft, &batch.CookedAt, &batch.FinishedAt, &batch.Note, &batch.SourceMealID, &batch.Revision, &batch.CreatedAt, &batch.UpdatedAt)
}
