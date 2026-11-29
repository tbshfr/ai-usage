-- OpenCode v1 rows came from @devtheops/opencode-plugin-otel, which reported
-- input without cache and output without reasoning. OpenCode v2's native
-- telemetry, the only one still ingested, reports both inclusively like
-- Copilot and Codex, and the canonical token expressions now treat
-- source 'opencode' that way. Rewrite the v1 rows into the inclusive form so
-- their canonical uncached input and non-reasoning output stay unchanged.
-- The rollups rebuild on startup because their definition changed.
UPDATE generations
SET input_tokens = CASE WHEN input_tokens IS NULL THEN NULL
        ELSE input_tokens + COALESCE(cache_read_tokens, 0) + COALESCE(cache_creation_tokens, 0) END,
    output_tokens = CASE WHEN output_tokens IS NULL THEN NULL
        ELSE output_tokens + COALESCE(reasoning_tokens, 0) END
WHERE source = 'opencode';
