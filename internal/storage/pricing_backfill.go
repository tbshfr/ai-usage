package storage

import (
	"context"
	"database/sql"
	"time"

	"github.com/tbshfr/ai-usage/internal/normalize"
)

// A scan covers one catalog and one set of effective manual prices.
const pricingBackfillJob = "historical-costs-v1"

func PricingBackfillComplete(ctx context.Context, db *sql.DB, manualHash []byte) (bool, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pricing_jobs
		WHERE name = ? AND manual_prices_hash = ?
		AND completed_at >= (SELECT fetched_at FROM pricing_catalog WHERE singleton = 1)`,
		pricingBackfillJob, manualHash).Scan(&n)
	return n > 0, err
}

func MissingHistoricalCosts(ctx context.Context, db *sql.DB, after string) ([]normalize.Generation, error) {
	return pricingRows(ctx, db, `cost IS NULL AND pricing_pending = 0 AND id > ?`, after)
}

func CompletePricingBackfill(ctx context.Context, db *sql.DB, now time.Time, manualHash []byte) error {
	_, err := db.ExecContext(ctx, `INSERT INTO pricing_jobs (name, completed_at, manual_prices_hash)
		VALUES (?, ?, ?) ON CONFLICT(name) DO UPDATE SET
		completed_at = excluded.completed_at, manual_prices_hash = excluded.manual_prices_hash`,
		pricingBackfillJob, now.UnixMilli(), manualHash)
	return err
}
