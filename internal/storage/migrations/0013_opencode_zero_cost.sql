-- OpenCode reports a cost of zero for OpenCode Go calls. Ingest now
-- leaves that unknown so the pricing worker estimates it at API rates.
-- Re-queue the zero rows stored before that change. Zero from other
-- providers is a free model and stays reported.
UPDATE generations
SET cost = NULL,
    cost_source = 'unknown',
    cost_reported_by_harness = 0,
    pricing_pending = 1,
    pricing_revision = pricing_revision + 1
WHERE source = 'opencode'
  AND provider = 'opencode-go'
  AND cost_reported_by_harness = 1
  AND cost = 0;
