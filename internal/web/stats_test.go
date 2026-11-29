package web

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tbshfr/ai-usage/internal/ingest"
	"github.com/tbshfr/ai-usage/internal/storage"
	"github.com/tbshfr/ai-usage/internal/storage/seedtest"
)

// seedDailyStats writes yesterday's and today's persisted counters with
// values distinctive enough to assert on in the rendered table.
func seedDailyStats(t *testing.T, db *sql.DB) {
	t.Helper()
	ctx := context.Background()
	rows := []storage.DailyStats{
		{Day: utcDate(time.Now().AddDate(0, 0, -1)), Received: 421, Stored: 400, Rejected: 12},
		{Day: utcDate(time.Now()), Received: 777, Normalized: 700},
	}
	for _, s := range rows {
		if err := storage.UpsertDailyStats(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStatsPageShowsTodayWithoutStatsFunc(t *testing.T) {
	db := seedtest.DB(t)
	seedDailyStats(t, db)
	// A nil stats func is documented as valid; today's persisted row is
	// then the best available data and must not be dropped.
	srv := httptest.NewServer(New(db, nil, nil, nil, "test"))
	defer srv.Close()

	status, body := get(t, srv.URL+"/settings/stats")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, "777", "700", "421", "Total (2 days)")
	wantContains(t, body, `href="/settings/stats" data-label="7d" class="active">7d</a>`, `href="/settings/stats?range=24h"`)
	wantContains(t, body, `<input type="hidden" name="range" value="7d">`)
	wantContains(t, body, `id="filter-bar"`)
	wantNotContains(t, body, `aria-label="Source"`, `aria-label="Provider"`, `aria-label="Model"`)
	wantNotContains(t, body, "(live)")
}

func TestStatsPage24hShowsYesterdayAndToday(t *testing.T) {
	db := seedtest.DB(t)
	seedDailyStats(t, db)
	if err := storage.UpsertDailyStats(context.Background(), db, storage.DailyStats{Day: utcDate(time.Now().AddDate(0, 0, -2)), Received: 999}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(db, nil, nil, nil, "test"))
	defer srv.Close()

	// "today" is the legacy alias for the rolling 24h preset.
	for _, rng := range []string{"24h", "today"} {
		status, body := get(t, srv.URL+"/settings/stats?range="+rng)
		if status != http.StatusOK {
			t.Fatalf("range %s: status %d", rng, status)
		}
		wantContains(t, body, "777", "421", "Total (2 days)", "the last 24 hours show both days",
			`data-label="24h" class="active">24h</a>`, `<input type="hidden" name="range" value="24h">`)
		wantNotContains(t, body, "999")

		_, body = get(t, srv.URL+"/fragments/stats?range="+rng)
		wantContains(t, body, "777", "421", "the last 24 hours show both days")
	}

	_, body := get(t, srv.URL+"/settings/stats")
	wantNotContains(t, body, "the last 24 hours show both days")
}

func TestStatsFilterPreservesExplicitRange(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/settings/stats?range=30d")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, `<input type="hidden" name="range" value="30d">`)
}

func TestStatsPageLiveRowReplacesPersistedToday(t *testing.T) {
	db := seedtest.DB(t)
	seedDailyStats(t, db)
	srv := httptest.NewServer(New(db, func() ingest.Stats {
		return ingest.Stats{Received: 888, Stored: 880}
	}, nil, nil, "test"))
	defer srv.Close()

	status, body := get(t, srv.URL+"/settings/stats")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, "888", "421", "Total (2 days)")
	wantContains(t, body, "(live)")
	// the persisted snapshot for today must be replaced, not merged
	wantNotContains(t, body, "777")
}

func TestStatsPageKeepsRejectionOnlyTodayWithLive(t *testing.T) {
	db := seedtest.DB(t)
	today := utcDate(time.Now())
	// Today's only activity was transport rejections: zero record
	// counters in stats_daily, but reason rows exist.
	if err := storage.UpsertDailyStats(context.Background(), db, storage.DailyStats{Day: today}); err != nil {
		t.Fatal(err)
	}
	if err := storage.UpsertDailyReasons(context.Background(), db, today, []storage.ReasonStat{
		{Kind: ingest.ReasonKindHTTPReject, Reason: ingest.ReasonUnauthorized, Count: 5},
	}); err != nil {
		t.Fatal(err)
	}
	// Live counters are all-zero in Stats (rejections never bump
	// Received) but carry the http_reject breakdown.
	srv := httptest.NewServer(New(db,
		func() ingest.Stats { return ingest.Stats{} },
		func() ingest.ReasonCounts {
			return ingest.ReasonCounts{ingest.ReasonKindHTTPReject: {ingest.ReasonUnauthorized: 5}}
		}, nil, "test"))
	defer srv.Close()

	status, body := get(t, srv.URL+"/settings/stats")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, today, "(live)")
}
