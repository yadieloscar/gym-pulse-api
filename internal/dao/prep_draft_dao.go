package dao

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const prepDraftLockNamespace = "prep-draft:"

// Statuses of a row in prep_draft_generations.
const (
	PrepDraftPending   = "pending"
	PrepDraftSucceeded = "succeeded"
	PrepDraftFailed    = "failed"
)

// PrepDraftDAO owns the ledger that bounds how many prep drafts the model
// provider writes for one athlete in one local day. It stores no draft, no
// request, and nothing the athlete typed: a row is a day, a status, and the
// model id.
type PrepDraftDAO interface {
	// Reserve counts the day's live attempts under a per-athlete advisory
	// lock and inserts a pending row when the day is below limit. used is
	// the count including the new row. When the day is full it inserts
	// nothing and returns uuid.Nil with the count as it stands.
	Reserve(ctx context.Context, userID uuid.UUID, localDate string, limit int, modelID string) (id uuid.UUID, used int, err error)
	// Complete marks a pending reservation succeeded or failed. A failed
	// attempt never counts against the athlete.
	Complete(ctx context.Context, id uuid.UUID, status string) error
	// CountToday reports the day's live attempts.
	CountToday(ctx context.Context, userID uuid.UUID, localDate string) (int, error)
}

type prepDraftDAO struct {
	pool *pgxpool.Pool
	// pendingWindow is how long a pending reservation counts. It exceeds the
	// provider deadline so a call in flight always holds its slot; a
	// reservation whose call never completed stops counting after it.
	pendingWindow string
}

// NewPrepDraftDAO builds the ledger. pendingWindow should be the provider
// timeout plus a margin.
func NewPrepDraftDAO(pool *pgxpool.Pool, pendingWindow time.Duration) PrepDraftDAO {
	return &prepDraftDAO{pool: pool, pendingWindow: fmt.Sprintf("%d seconds", int(pendingWindow.Seconds()))}
}

// livePrepDraftCountQuery counts succeeded rows plus pending rows younger
// than the pending window; failed and stale pending rows never count.
const livePrepDraftCountQuery = `
		SELECT count(*) FROM prep_draft_generations
		WHERE user_id=$1 AND local_date=$2
		  AND (status = 'succeeded' OR (status = 'pending' AND created_at > now() - $3::interval))`

func (r *prepDraftDAO) Reserve(ctx context.Context, userID uuid.UUID, localDate string, limit int, modelID string) (uuid.UUID, int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, 0, fmt.Errorf("beginning prep draft reservation: %w", err)
	}
	defer tx.Rollback(ctx)

	if err := lockUserDomain(ctx, tx, prepDraftLockNamespace, userID); err != nil {
		return uuid.Nil, 0, err
	}
	var used int
	if err := tx.QueryRow(ctx, livePrepDraftCountQuery, userID, localDate, r.pendingWindow).Scan(&used); err != nil {
		return uuid.Nil, 0, fmt.Errorf("counting prep drafts: %w", err)
	}
	if used >= limit {
		return uuid.Nil, used, nil
	}
	id := uuid.New()
	if _, err := tx.Exec(ctx, `
		INSERT INTO prep_draft_generations (id, user_id, local_date, status, model)
		VALUES ($1, $2, $3, 'pending', $4)`, id, userID, localDate, modelID); err != nil {
		return uuid.Nil, 0, fmt.Errorf("inserting prep draft reservation: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, 0, fmt.Errorf("committing prep draft reservation: %w", err)
	}
	return id, used + 1, nil
}

func (r *prepDraftDAO) Complete(ctx context.Context, id uuid.UUID, status string) error {
	if _, err := r.pool.Exec(ctx, `
		UPDATE prep_draft_generations SET status=$2, completed_at=now()
		WHERE id=$1 AND status = 'pending'`, id, status); err != nil {
		return fmt.Errorf("completing prep draft reservation: %w", err)
	}
	return nil
}

func (r *prepDraftDAO) CountToday(ctx context.Context, userID uuid.UUID, localDate string) (int, error) {
	var used int
	if err := r.pool.QueryRow(ctx, livePrepDraftCountQuery, userID, localDate, r.pendingWindow).Scan(&used); err != nil {
		return 0, fmt.Errorf("counting prep drafts: %w", err)
	}
	return used, nil
}
