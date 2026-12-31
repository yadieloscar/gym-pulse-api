package dao

import (
	"strings"
	"testing"
)

func prepDAOBody(t *testing.T, source, from, to string) string {
	t.Helper()
	start := strings.Index(source, from)
	end := strings.Index(source, to)
	if start < 0 || end < start {
		t.Fatalf("%q to %q not found", from, to)
	}
	return source[start:end]
}

// Logging a portion is one transaction in one order: nothing is written
// before the batch and the day are locked, the day is summed once, and the
// count moves in the same transaction as the entries.
func TestPrepDAOLogPortionKeepsAtomicOrder(t *testing.T) {
	source := daoSource(t, "prep_dao.go")
	body := prepDAOBody(t, source, "func (r *prepDAO) LogPortion(", "func checkOpenPrepBatches(")
	assertMarkersInOrder(t, body,
		"lockUserDomain(ctx, tx, nutritionLockNamespace",
		"findIdempotency(ctx, tx, userID, prepBatchLogScope",
		"lockPrepBatch(ctx, tx, userID, batchID)",
		"if !item.Available {",
		"lockNutritionDay(ctx, tx, userID, date)",
		"convertTypedTotals(ctx, tx, userID, date, day)",
		"LoggedAt: loggedAt.Add(time.Duration(i) * time.Microsecond)",
		"insertFoodEntry(ctx, tx, userID, entry)",
		"recomputeNutritionDay(ctx, tx, userID, date, day)",
		"portions_left=GREATEST(b.portions_left - 1, 0)",
		"insertIdempotency(ctx, tx, userID, prepRecord(prepBatchLogScope",
		"tx.Commit(ctx)",
	)
	if strings.Count(body, "defer tx.Rollback(ctx)") != 1 {
		t.Fatal("early returns rely on one deferred rollback so a failed item logs nothing")
	}
	if strings.Count(body, "recomputeNutritionDay(") != 1 {
		t.Fatal("the day is summed once per portion, not once per item")
	}
	for _, marker := range []string{
		"cooked_at=COALESCE(b.cooked_at, now())",
		"finished_at=CASE WHEN b.portions_left <= 1 THEN COALESCE(b.finished_at, now()) END",
		"revision=revision+1",
	} {
		if !strings.Contains(body, marker) {
			t.Fatalf("the portion log must keep %q", marker)
		}
	}
	if strings.Contains(body, "expected_revision") || strings.Contains(body, "revisionConflict(") {
		t.Fatal("a portion log carries no revision, so a queued log is never stale")
	}
	if strings.Contains(body, "PrepBatchLimitError") || strings.Contains(body, "checkOpenPrepBatches(") {
		t.Fatal("a portion log is never refused because of a count")
	}
}

func TestPrepDAOMutationsLockReplayAndCheckRevision(t *testing.T) {
	source := daoSource(t, "prep_dao.go")
	add := prepDAOBody(t, source, "func (r *prepDAO) AddBatch(", "func (r *prepDAO) ChangeBatch(")
	assertMarkersInOrder(t, add,
		"lockUserDomain(ctx, tx, nutritionLockNamespace",
		"findIdempotency(ctx, tx, userID, prepBatchAddScope",
		"SELECT name, section FROM saved_meals",
		"WHERE user_id=$1 AND id=$2",
		"checkOpenPrepBatches(ctx, tx, userID)",
		"INSERT INTO prep_batches AS b (id, user_id, source_meal_id, name, section, portions, portions_left, note)",
		"INSERT INTO prep_batch_items (id, batch_id, position, catalog_food_id, user_food_id, serving_label, serving_g, amount)",
		"WHERE m.user_id=$1 AND m.id=$2",
		"loadPrepItems(ctx, tx, userID, &batch)",
		"insertIdempotency(ctx, tx, userID, prepRecord(prepBatchAddScope",
		"tx.Commit(ctx)",
	)
	change := prepDAOBody(t, source, "func (r *prepDAO) ChangeBatch(", "func (r *prepDAO) RemoveBatch(")
	assertMarkersInOrder(t, change,
		"lockUserDomain(ctx, tx, nutritionLockNamespace",
		"findIdempotency(ctx, tx, userID, prepBatchChangeScope",
		"lockPrepBatch(ctx, tx, userID, batchID)",
		"*req.ExpectedRevision != existing.Revision",
		"model.ApplyPrepBatchChange(existing, req)",
		"if change.Reopens {",
		"checkOpenPrepBatches(ctx, tx, userID)",
		"UPDATE prep_batches AS b",
		"revision=revision+1",
		"WHERE b.user_id=$1 AND b.id=$2",
		"insertIdempotency(ctx, tx, userID, prepRecord(prepBatchChangeScope",
		"tx.Commit(ctx)",
	)
	remove := prepDAOBody(t, source, "func (r *prepDAO) RemoveBatch(", "// LogPortion inserts")
	assertMarkersInOrder(t, remove,
		"lockUserDomain(ctx, tx, nutritionLockNamespace",
		"findIdempotency(ctx, tx, userID, prepBatchRemoveScope",
		"lockPrepBatch(ctx, tx, userID, batchID)",
		"expectedRevision != existing.Revision",
		"DELETE FROM prep_batches WHERE user_id=$1 AND id=$2",
		"insertIdempotency(ctx, tx, userID, prepRecord(prepBatchRemoveScope",
		"tx.Commit(ctx)",
	)
	for label, body := range map[string]string{"add": add, "change": change, "remove": remove} {
		if strings.Count(body, "defer tx.Rollback(ctx)") != 1 {
			t.Fatalf("%s: early returns rely on one deferred rollback", label)
		}
		if strings.Contains(body, "food_entries") || strings.Contains(body, "nutrition_days") {
			t.Fatalf("%s: changing a batch must never touch a logged day", label)
		}
	}
}

// Every statement that reads or writes a batch names its owner, so an
// unknown batch and another athlete's batch are the same not-found.
func TestPrepDAOScopesEveryStatementToTheOwner(t *testing.T) {
	source := daoSource(t, "prep_dao.go")
	for _, marker := range []string{
		"WHERE b.user_id=$1 AND b.finished_at IS NULL",
		"WHERE b.user_id=$1 AND b.finished_at IS NOT NULL",
		"WHERE b.user_id=$1 AND b.id=$2\n\t\tFOR UPDATE",
		"WHERE b.user_id=$1 AND b.id = ANY($2)",
		"SELECT count(*) FROM prep_batches WHERE user_id=$1 AND finished_at IS NULL",
		"JOIN prep_batches b ON b.id = $3 AND b.user_id = m.user_id",
	} {
		if !strings.Contains(source, marker) {
			t.Fatalf("prep_dao.go must keep %q", marker)
		}
	}
	if strings.Count(source, `&model.NotFoundError{Message: "prep batch not found"}`) != 1 {
		t.Fatal("one shared not-found for unknown and foreign batches")
	}
	list := prepDAOBody(t, source, "func (r *prepDAO) ListPrep(", "// AddBatch copies")
	if !strings.Contains(list, "pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}") {
		t.Fatal("the list reads batches, items, and foods in one read-only snapshot")
	}
	if !strings.Contains(list, "LIMIT $2`, userID, model.FinishedPrepBatchesShown") {
		t.Fatal("the list caps finished batches")
	}
}

// A batch stores no energy or macro value: its tables hold only what was
// planned, never what a portion gives.
func TestPrepMigrationStoresNoNutritionValues(t *testing.T) {
	migration := daoSource(t, "../../migrations/064_create_prep_batches.up.sql")
	for _, column := range []string{"energy_kcal", "protein_g", "carbs_g", "fat_g"} {
		if strings.Contains(migration, column) {
			t.Fatalf("the prep tables must not store %s", column)
		}
	}
	for _, marker := range []string{
		"source_meal_id  UUID REFERENCES saved_meals(id) ON DELETE SET NULL",
		"CONSTRAINT ck_prep_batches_left CHECK (portions_left BETWEEN 0 AND portions)",
		"CONSTRAINT ck_prep_batches_to_cook CHECK (cooked_at IS NOT NULL OR portions_left = portions)",
		"(finished_at IS NOT NULL) = (cooked_at IS NOT NULL AND portions_left = 0)",
		"batch_id         UUID NOT NULL REFERENCES prep_batches(id) ON DELETE CASCADE",
		"ON DELETE NO ACTION DEFERRABLE INITIALLY DEFERRED",
	} {
		if !strings.Contains(migration, marker) {
			t.Fatalf("migration 064 must keep %q", marker)
		}
	}
}

func TestAccountCleanupRemovesPrepBatchesBeforeMealsAndOwnFoods(t *testing.T) {
	source := daoSource(t, "account_dao.go")
	batches := strings.Index(source, "DELETE FROM prep_batches WHERE user_id = $1")
	meals := strings.Index(source, "DELETE FROM saved_meals WHERE user_id = $1")
	foods := strings.Index(source, "DELETE FROM user_foods WHERE user_id = $1")
	if batches < 0 || batches > meals || batches > foods {
		t.Fatal("account deletion must remove prep_batches before saved_meals and user_foods: batch items reference own foods")
	}
}

func TestFoodEntriesCarryNoLinkToABatch(t *testing.T) {
	if strings.Contains(daoSource(t, "food_entry_dao.go"), "prep_batch") {
		t.Fatal("food entries carry no link to a prep batch, so removing a batch never changes a logged day")
	}
}
