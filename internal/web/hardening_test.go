package web

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tbshfr/ai-usage/internal/normalize"
	"github.com/tbshfr/ai-usage/internal/storage"
	"github.com/tbshfr/ai-usage/internal/storage/seedtest"
)

// serverOnDB serves the dashboard against an existing database (unlike
// newServer, which seeds its own).
func serverOnDB(t *testing.T, db *sql.DB) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(New(db, nil, nil, nil, "test"))
	t.Cleanup(srv.Close)
	return srv
}

// Unknown models fall back to their raw model and provider values.
func TestDetailRendersUnknownModel(t *testing.T) {
	ctx := context.Background()
	db := seedtest.EmptyDB(t)
	gen := normalize.Generation{
		ID:          "unknown-model",
		Timestamp:   time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
		Source:      "copilot",
		ServiceName: "copilot-chat",
		Provider:    "acme-cloud",
		Model:       "mystery-model-9000",
		InputTokens: ptr64(123),
		TraceID:     "t1",
		SpanID:      "s1",
	}
	if inserted, err := storage.InsertGeneration(ctx, db, gen); err != nil || !inserted {
		t.Fatalf("insert: inserted=%v err=%v", inserted, err)
	}

	srv := serverOnDB(t, db)
	status, body := get(t, srv.URL+"/sessions/generation-details/unknown-model")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body,
		"mystery-model-9000", // raw model kept, no rewrite
		"acme-cloud",         // raw provider kept
		"123",                // input tokens shown
		"<dt>Cost</dt><dd>—</dd>",
	)
	wantNotContains(t, body, "anthropic", "openai", "$")

	// breakdown table shows the unknown creator for the unknown model
	// (range=all: the seed predates the today default)
	status, body = get(t, srv.URL+"/breakdowns?range=all")
	if status != http.StatusOK {
		t.Fatalf("breakdowns status %d", status)
	}
	wantContains(t, body, "mystery-model-9000", "unknown", "acme-cloud")
}

// Missing token columns render as an em dash in the detail view.
func TestDetailRendersSparseTokens(t *testing.T) {
	ctx := context.Background()
	db := seedtest.EmptyDB(t)
	gen := normalize.Generation{
		ID:          "sparse",
		Timestamp:   time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC),
		Source:      "opencode",
		ServiceName: "opencode",
		Provider:    "anthropic",
		Model:       "claude-haiku-4-5-20251001",
		InputTokens: ptr64(10),
		TraceID:     "t1",
		SpanID:      "s1",
	}
	if inserted, err := storage.InsertGeneration(ctx, db, gen); err != nil || !inserted {
		t.Fatalf("insert: inserted=%v err=%v", inserted, err)
	}

	srv := serverOnDB(t, db)
	status, body := get(t, srv.URL+"/sessions/generation-details/sparse")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, ">10<", "<dt>Cost</dt><dd>—</dd>")
	for _, absent := range []string{"Output tokens</dt><dd>0", "Reasoning tokens</dt><dd>0"} {
		if strings.Contains(body, absent) {
			t.Errorf("sparse detail renders %q as 0; want em dash", absent)
		}
	}
}

func ptr64(v int64) *int64 { return &v }

func TestDetailShowsToken(t *testing.T) {
	ctx := context.Background()
	db := seedtest.EmptyDB(t)
	workID, err := storage.CreateToken(ctx, db, "laptop", "work & co", sha256.Sum256([]byte("a")), "aaaa")
	if err != nil {
		t.Fatal(err)
	}
	loneID, err := storage.CreateToken(ctx, db, "lone", "", sha256.Sum256([]byte("b")), "bbbb")
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.RevokeToken(ctx, db, loneID); err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for _, g := range []normalize.Generation{
		{ID: "work", Timestamp: ts, Source: normalize.SourceOpenCode, SpanID: "s1", TokenID: workID},
		{ID: "lone", Timestamp: ts, Source: normalize.SourceOpenCode, SpanID: "s2", TokenID: loneID},
		{ID: "anon", Timestamp: ts, Source: normalize.SourceOpenCode, SpanID: "s3"},
		{ID: "gone", Timestamp: ts, Source: normalize.SourceOpenCode, SpanID: "s4", TokenID: 999},
	} {
		if _, err := storage.InsertGeneration(ctx, db, g); err != nil {
			t.Fatal(err)
		}
	}
	srv := serverOnDB(t, db)

	cases := []struct {
		id   string
		want []string
	}{
		{"work", []string{
			fmt.Sprintf(`<dt>OTLP token</dt><dd>laptop <a class="detail-filter" href="/sessions?range=all&token=%d"`, workID),
			`<dt>Token group</dt><dd>work &amp; co <a class="detail-filter" href="/sessions?range=all&group=work%20%26%20co"`,
		}},
		{"lone", []string{
			`<dt>OTLP token</dt><dd>lone <span class="muted">(revoked)</span>`,
			"<dt>Token group</dt><dd>—</dd>",
		}},
		{"anon", []string{"<dt>OTLP token</dt><dd>Unauthenticated</dd>", "<dt>Token group</dt><dd>—</dd>"}},
		{"gone", []string{"<dt>OTLP token</dt><dd>Unknown token #999</dd>"}},
	}
	for _, c := range cases {
		status, body := get(t, srv.URL+"/sessions/generation-details/"+c.id)
		if status != http.StatusOK {
			t.Fatalf("%s: status %d", c.id, status)
		}
		wantContains(t, body, c.want...)
	}
}
