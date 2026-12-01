package storage

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenCodeMigrationKeepsCanonicalTokens(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		v, err := versionOf(f)
		if err != nil {
			t.Fatal(err)
		}
		if v < 12 {
			if err := apply(db, v, f); err != nil {
				t.Fatal(err)
			}
		}
	}
	// v1 plugin rows: input excludes cache, output excludes reasoning.
	if _, err := db.Exec(`INSERT INTO generations
		(id, timestamp, source, input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens, reasoning_tokens, created_at) VALUES
		('full',     1, 'opencode', 10,   20,   3,    4,    5,    1),
		('nocache',  1, 'opencode', 10,   20,   NULL, NULL, NULL, 1),
		('noinput',  1, 'opencode', NULL, NULL, 3,    NULL, 5,    1),
		('copilot',  1, 'copilot',  10,   20,   3,    4,    5,    1)`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}

	ptr := func(p *int64) any {
		if p == nil {
			return nil
		}
		return *p
	}
	for _, tc := range []struct {
		id                           string
		rawIn, rawOut, canIn, canOut any
	}{
		{"full", int64(17), int64(25), int64(10), int64(20)},
		{"nocache", int64(10), int64(20), int64(10), int64(20)},
		{"noinput", nil, nil, nil, nil},
		{"copilot", int64(10), int64(20), int64(3), int64(15)},
	} {
		g, ok, err := GenerationByID(context.Background(), db, tc.id)
		if err != nil || !ok {
			t.Fatalf("%s: ok=%v err=%v", tc.id, ok, err)
		}
		if ptr(g.InputTokens) != tc.rawIn || ptr(g.OutputTokens) != tc.rawOut {
			t.Errorf("%s raw = %v/%v, want %v/%v", tc.id, ptr(g.InputTokens), ptr(g.OutputTokens), tc.rawIn, tc.rawOut)
		}
		if ptr(g.UncachedInput()) != tc.canIn || ptr(g.NonReasoningOutput()) != tc.canOut {
			t.Errorf("%s canonical = %v/%v, want %v/%v", tc.id, ptr(g.UncachedInput()), ptr(g.NonReasoningOutput()), tc.canIn, tc.canOut)
		}
	}
}

func TestOpenCodeZeroCostMigrationRequeuesPricing(t *testing.T) {
	db, err := Open(context.Background(), filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	files, err := migrationFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		v, err := versionOf(f)
		if err != nil {
			t.Fatal(err)
		}
		if v < 13 {
			if err := apply(db, v, f); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.Exec(`INSERT INTO generations
		(id, timestamp, source, provider, model, input_tokens, output_tokens, cost, cost_reported_by_harness, cost_source, pricing_pending, created_at) VALUES
		('go',   1, 'opencode', 'opencode-go', 'kimi-k2.6',  100, 10, 0,    1, 'harness', 0, 1),
		('free', 1, 'opencode', 'opencode',    'big-pickle', 100, 10, 0,    1, 'harness', 0, 1),
		('paid', 1, 'opencode', 'opencode-go', 'kimi-k2.6',  100, 10, 0.01, 1, 'harness', 0, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db, nil); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id       string
		cost     any
		reported bool
		source   string
		pending  bool
	}{
		{"go", nil, false, "unknown", true},
		{"free", 0.0, true, "harness", false},
		{"paid", 0.01, true, "harness", false},
	} {
		var cost any
		var reported, pending bool
		var source string
		if err := db.QueryRow(`SELECT cost, cost_reported_by_harness, cost_source, pricing_pending FROM generations WHERE id = ?`, tc.id).
			Scan(&cost, &reported, &source, &pending); err != nil {
			t.Fatal(err)
		}
		if cost != tc.cost || reported != tc.reported || source != tc.source || pending != tc.pending {
			t.Errorf("%s = %v/%v/%q/%v, want %v/%v/%q/%v", tc.id, cost, reported, source, pending, tc.cost, tc.reported, tc.source, tc.pending)
		}
	}
}
