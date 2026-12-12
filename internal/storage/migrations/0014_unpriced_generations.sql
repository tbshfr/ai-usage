-- Catalog refreshes scan unresolved history in generation ID order.
CREATE INDEX idx_generations_unpriced ON generations(id)
WHERE cost IS NULL AND pricing_pending = 0;

-- An older marker cannot tell us which manual prices were available.
ALTER TABLE pricing_jobs ADD COLUMN manual_prices_hash BLOB;
