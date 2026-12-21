package web

import (
	"context"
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

const fullRangeQuery = "from=2024-01-01&to=2026-04-01"

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(New(seedtest.DB(t), nil, nil, nil, "test"))
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body := readAll(t, resp)
	return resp.StatusCode, body
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return b.String()
}

func wantContains(t *testing.T, body string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if !strings.Contains(body, s) {
			t.Errorf("rendered HTML missing %q", s)
		}
	}
}

func wantNotContains(t *testing.T, body string, subs ...string) {
	t.Helper()
	for _, s := range subs {
		if strings.Contains(body, s) {
			t.Errorf("rendered HTML unexpectedly contains %q", s)
		}
	}
}

func TestDashboardPageRenders(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/?"+fullRangeQuery)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body,
		"OpenCode", "VS Code Copilot",
		staticURL("vendor/htmx.min.js"),
		staticURL("vendor/hx-sse.min.js"),
		"Last 24 hours", "tokens in the last 24h", "Last 7 days", "Last 30 days", "All time",
		"hit 16.8%",
		"3,682",       // all-time total tokens (copilot cache and reasoning counted once)
		"20 requests", // all-time requests
		"period=today", "period=week", "period=month", "period=all",
		"All sources", "All providers", "All models",
		`<option value="claude-haiku-4-5-20251001"`,
		"Daily activity", "Tokens per UTC day over the last year",
		"Calendar", "Rolling", `id="filter-bar"`,
	)
	wantContains(t, body, `href="/trends?range=7d"`)
	// Cost is not on the dashboard cards — only in the detail expansion.
	wantNotContains(t, body, "$2.8500", "Usage over time")
}

func TestDashboardRollingPeriodModes(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/?period_mode=rolling")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, `name="period_mode" value="rolling" autocomplete="off" checked`)
	wantContains(t, body, `<span class="stat-label">Last 24 hours</span>`, `<span class="stat-label">Last 7 days</span>`, `<span class="stat-label">Last 30 days</span>`)
	wantNotContains(t, body, `<span class="stat-label">Today</span>`, "tokens today")

	_, body = get(t, srv.URL+"/fragments/period-detail?period=today&period_mode=rolling")
	wantContains(t, body, "Last 24 hours &mdash; details")
}

func TestDashboardCalendarPeriodMode(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/?period_mode=calendar")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, `name="period_mode" value="calendar" autocomplete="off" checked`)
	// Calendar mode keeps the midnight-anchored day.
	wantContains(t, body, `<span class="stat-label">Today</span>`, "tokens today", `<span class="stat-label">This week</span>`, `<span class="stat-label">This month</span>`)
	wantNotContains(t, body, "Last 24 hours")

	_, body = get(t, srv.URL+"/fragments/period-detail?period=today&period_mode=calendar")
	wantContains(t, body, "Today &mdash; details")
}

func TestDashboardUsesSavedPeriodMode(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	_, body := get(t, srv.URL+"/")
	wantContains(t, body, `name="period_mode" value="rolling" autocomplete="off" checked`, "Last 24 hours")

	if status, response, _ := do(t, srv, "PUT", "/settings/preferences/periods", `{"mode":"calendar"}`, nil); status != http.StatusNoContent {
		t.Fatalf("save periods: %d %s", status, response)
	}
	_, body = get(t, srv.URL+"/")
	wantContains(t, body, `name="period_mode" value="calendar" autocomplete="off" checked`, `<span class="stat-label">Today</span>`)
	_, body = get(t, srv.URL+"/fragments/period-detail?period=today")
	wantContains(t, body, "Today &mdash; details")

	_, body = get(t, srv.URL+"/?period_mode=rolling")
	wantContains(t, body, `name="period_mode" value="rolling" autocomplete="off" checked`, "Last 24 hours")
}

func TestPeriodStartTodayRollingVsCalendar(t *testing.T) {
	now := time.Date(2026, 3, 4, 1, 30, 0, 0, time.UTC)
	from, label, ok := periodStart("today", now, periodModes{Rolling: true})
	if !ok || label != "Last 24 hours" || !from.Equal(now.Add(-24*time.Hour)) {
		t.Errorf("rolling today = %v %q %v", from, label, ok)
	}
	from, label, ok = periodStart("today", now, periodModes{})
	if !ok || label != "Today" || !from.Equal(time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("calendar today = %v %q %v", from, label, ok)
	}
}

// TestRolling24hWindowCountsAcrossMidnight seeds rows 1h, 23h, and 25h old:
// the rolling window must count the first two (whatever side of UTC midnight
// they fall on) and drop the third, while calendar mode cuts at midnight.
func TestRolling24hWindowCountsAcrossMidnight(t *testing.T) {
	db := seedtest.EmptyDB(t)
	now := time.Now().UTC()
	rows := []struct {
		age    time.Duration
		tokens int64
	}{{time.Hour, 1001}, {23 * time.Hour, 20020}, {25 * time.Hour, 300300}}
	var calendar int64
	for i, r := range rows {
		ts := now.Add(-r.age)
		if !ts.Before(startOfDay(now)) {
			calendar += r.tokens
		}
		if _, err := storage.InsertGeneration(context.Background(), db, normalize.Generation{
			ID: fmt.Sprintf("g%d", i), Timestamp: ts, Source: "opencode", ServiceName: "opencode",
			Provider: "anthropic", Model: "claude-haiku-4-5", InputTokens: seedtest.IP(r.tokens),
			TraceID: fmt.Sprintf("t%d", i), SpanID: fmt.Sprintf("s%d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	srv := newServerFromDB(t, db)
	defer srv.Close()

	_, body := get(t, srv.URL+"/fragments/period-detail?period=today&period_mode=rolling")
	wantContains(t, body, "Last 24 hours &mdash; details", "21,021")
	wantNotContains(t, body, "321,321")

	_, body = get(t, srv.URL+"/fragments/period-detail?period=today&period_mode=calendar")
	wantContains(t, body, "Today &mdash; details", commas(calendar))

	_, body = get(t, srv.URL+"/?period_mode=rolling")
	wantContains(t, body, `<div class="stat-mid">21,021</div>`)
}

// TestHeatmapDayDetail seeds rows on two UTC days: a heatmap cell links to
// its day, and the day detail counts only that whole day.
func TestHeatmapDayDetail(t *testing.T) {
	db := seedtest.EmptyDB(t)
	day := startOfDay(time.Now().UTC()).AddDate(0, 0, -3)
	rows := []struct {
		ts     time.Time
		tokens int64
	}{
		{day.Add(time.Minute), 1001},
		{day.Add(23*time.Hour + 59*time.Minute), 20020},
		{day.Add(-time.Minute), 300300},
		{day.Add(24 * time.Hour), 4000400},
	}
	for i, r := range rows {
		if _, err := storage.InsertGeneration(context.Background(), db, normalize.Generation{
			ID: fmt.Sprintf("g%d", i), Timestamp: r.ts, Source: "opencode", ServiceName: "opencode",
			Provider: "anthropic", Model: "claude-haiku-4-5", InputTokens: seedtest.IP(r.tokens),
			TraceID: fmt.Sprintf("t%d", i), SpanID: fmt.Sprintf("s%d", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	srv := newServerFromDB(t, db)
	defer srv.Close()

	iso := day.Format("2006-01-02")
	_, body := get(t, srv.URL+"/")
	wantContains(t, body, `hx-get="/fragments/period-detail?day=`+iso+`"`)

	status, body := get(t, srv.URL+"/fragments/period-detail?day="+iso)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, day.Format("Mon, Jan 2, 2006")+" &mdash; details", "21,021")
	wantNotContains(t, body, "321,321", "4,021,421")

	_, body = get(t, srv.URL+"/fragments/period-detail?day="+iso+"&source=copilot")
	wantNotContains(t, body, "21,021")

	if status, _ = get(t, srv.URL+"/fragments/period-detail?day=nonsense"); status != http.StatusBadRequest {
		t.Errorf("invalid day status %d, want 400", status)
	}
}

func TestParseFilterDefaultsToRolling24h(t *testing.T) {
	for _, rng := range []string{"", "24h", "today"} {
		req := httptest.NewRequest(http.MethodGet, "/trends?range="+rng, nil)
		before := time.Now().UTC().Add(-24 * time.Hour)
		f, u, err := parseFilter(req)
		after := time.Now().UTC().Add(-24 * time.Hour)
		if err != nil {
			t.Fatalf("range %q: %v", rng, err)
		}
		if f.From.Before(before) || f.From.After(after) || !f.To.IsZero() {
			t.Errorf("range %q: from %v, want now-24h", rng, f.From)
		}
		if rng != "" && u.Range != "24h" {
			t.Errorf("range %q: normalized to %q, want 24h", rng, u.Range)
		}
	}
}

func TestPresetsShow24hPill(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	for _, path := range []string{"/trends", "/breakdowns", "/sessions", "/trends?range=today"} {
		status, body := get(t, srv.URL+path)
		if status != http.StatusOK {
			t.Fatalf("%s: status %d", path, status)
		}
		wantContains(t, body, `data-label="24h" class="active">24h</a>`)
		wantNotContains(t, body, `>Today</a>`)
	}
}

func TestTrendsModelLeaderboardMetricsAndFragment(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/trends?"+fullRangeQuery)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, "Top models", `name="rank_by"`, `value="tokens" selected`,
		`hx-include="#filter-bar, #leaderboard-controls"`,
		`gpt-5.6-luna`, `gpt-4.1`, `claude-haiku-4-5-20251001`)
	if strings.Index(body, `gpt-5.6-luna</strong>`) > strings.Index(body, `gpt-4.1</strong>`) {
		t.Error("default token leaderboard order is wrong")
	}
	wantContains(t, body, `<rect width="100.00%"`)

	status, body = get(t, srv.URL+"/fragments/trends?"+fullRangeQuery+"&rank_by=days")
	if status != http.StatusOK {
		t.Fatalf("days fragment status %d", status)
	}
	wantContains(t, body, `value="days" selected`, "Copilot autocomplete, title, and progress helpers are excluded", `6 <small>days</small>`)
	if strings.Index(body, `claude-haiku-4-5-20251001</strong>`) > strings.Index(body, `gpt-5.6-luna</strong>`) {
		t.Error("distinct-day leaderboard order is wrong")
	}

	status, body = get(t, srv.URL+"/fragments/trends?"+fullRangeQuery+"&rank_by=cost")
	if status != http.StatusOK {
		t.Fatalf("cost fragment status %d", status)
	}
	wantContains(t, body, `value="cost" selected`, "$2.8500", "Models with no cost data are excluded")
	wantNotContains(t, body, `gpt-5.6-luna</strong>`)
	status, body = get(t, srv.URL+"/trends?range=all&rank_by=cost")
	if status != http.StatusOK {
		t.Fatalf("cost page status %d", status)
	}
	wantContains(t, body, `href="/trends?range=7d&amp;rank_by=cost"`)
	status, body = get(t, srv.URL+"/trends?range=all&conversation=conv-copilot&rank_by=cost")
	if status != http.StatusOK {
		t.Fatalf("conversation cost page status %d", status)
	}
	wantContains(t, body, `class="chip" href="/trends?range=all&amp;rank_by=cost"`)

	status, body = get(t, srv.URL+"/fragments/trends?"+fullRangeQuery+"&rank_by=cost&source=copilot")
	if status != http.StatusOK {
		t.Fatalf("filtered cost fragment status %d", status)
	}
	wantContains(t, body, "No model cost data in this timeframe.")
}

func TestTrendsModelLeaderboardPlainFormPreservesFilters(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/trends?range=all&source=copilot&provider=github&model=gpt-4.1&conversation=conv-copilot&rank_by=days&bucket=month")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	start := strings.Index(body, `<form id="leaderboard-controls"`)
	if start < 0 {
		t.Fatal("leaderboard form missing")
	}
	end := strings.Index(body[start:], `</form>`)
	if end < 0 {
		t.Fatal("leaderboard form closing tag missing")
	}
	form := body[start : start+end]
	wantContains(t, form, `<noscript>`,
		`name="range" value="all"`, `name="source" value="copilot"`,
		`name="provider" value="github"`, `name="model" value="gpt-4.1"`,
		`name="conversation" value="conv-copilot"`, `name="bucket" value="month"`)

	status, body = get(t, srv.URL+"/trends?from=2026-03-01&to=2026-03-03&conversation=conv-copilot&rank_by=days")
	if status != http.StatusOK {
		t.Fatalf("explicit range status %d", status)
	}
	wantContains(t, body, `class="chip" href="/trends?from=2026-03-01&amp;rank_by=days&amp;to=2026-03-03"`)
	start = strings.Index(body, `<form id="leaderboard-controls"`)
	end = strings.Index(body[start:], `</form>`)
	form = body[start : start+end]
	wantContains(t, form, `name="from" value="2026-03-01"`, `name="to" value="2026-03-03"`)
}

func TestTrendsModelLeaderboardUsesSelectedDateRange(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/trends?from=2026-03-01&to=2026-03-03")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, `gpt-5.6-luna</strong>`, `120 <small>tokens</small>`,
		`<input type="hidden" name="from" value="2026-03-01">`, `<input type="hidden" name="to" value="2026-03-03">`)
	wantNotContains(t, body, `1,970 <small>tokens</small>`)
}

func TestTrendsModelLeaderboardRejectsInvalidSelection(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, _ := get(t, srv.URL+"/fragments/trends?rank_by=requests")
	if status != http.StatusBadRequest {
		t.Errorf("invalid metric: status %d, want 400", status)
	}
}

func TestFooterShowsVersion(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, "All timestamps are UTC.", "AI Usage · ", `href="https://github.com/tbshfr/ai-usage/releases/tag/test"`, `aria-label="Release notes for test">test</a>`)
}

func TestPeriodDetailFragmentHasCost(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/fragments/period-detail?period=all&"+fullRangeQuery)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, "All time &mdash; details", "$2.8500 (8 known, 12 without cost data)", "Cache hit rate", "16.8%")
	if i, j := strings.Index(body, "<dt>Output</dt>"), strings.Index(body, "<dt>Reasoning</dt>"); i == -1 || j == -1 || j < i {
		t.Errorf("period detail: Reasoning must follow Output (i=%d, j=%d)", i, j)
	}

	// unknown cost must stay "—", never $0.00
	_, body = get(t, srv.URL+"/fragments/period-detail?period=all&"+fullRangeQuery+"&source=copilot")
	wantContains(t, body, "—")
	wantNotContains(t, body, "$0.00", "$")

	// close action: empty period renders an empty body
	status, body = get(t, srv.URL+"/fragments/period-detail")
	if status != http.StatusOK || body != "" {
		t.Errorf("close action: status %d body %q", status, body)
	}

	status, _ = get(t, srv.URL+"/fragments/period-detail?period=nonsense")
	if status != http.StatusBadRequest {
		t.Errorf("invalid period: status %d, want 400", status)
	}
}

func TestPeriodDetailCostEstimatedIsDisjointFromKnown(t *testing.T) {
	db := seedtest.DB(t)
	if _, err := db.Exec(`UPDATE generations SET cost_source = 'openrouter' WHERE id = 'o1'`); err != nil {
		t.Fatal(err)
	}
	srv := newServerFromDB(t, db)
	defer srv.Close()
	status, body := get(t, srv.URL+"/fragments/period-detail?period=all&"+fullRangeQuery)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	// 7 reported + 1 estimated + 12 unknown = 20 requests
	wantContains(t, body, "≈ $2.8500 (7 known, 1 estimated, 12 without cost data)")
}

func TestTrendsAllUsesMatchingHistoryForGrouping(t *testing.T) {
	db := seedtest.DB(t)
	now := time.Now()
	if _, err := db.Exec(`UPDATE generations SET timestamp = ?`, now.Add(-14*24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE generations SET timestamp = ? WHERE source = 'opencode'`, now.Add(-3*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	srv := newServerFromDB(t, db)
	defer srv.Close()

	_, body := get(t, srv.URL+"/trends?range=all")
	wantContains(t, body, `value="hour" disabled`, `value="day" checked`, `value="week">`)
	_, body = get(t, srv.URL+"/trends?range=all&source=opencode")
	wantContains(t, body, `value="hour" checked`, `value="day">`, `value="week">`)
	_, body = get(t, srv.URL+"/fragments/trends?range=all&source=opencode&bucket=day")
	wantContains(t, body, `"span":86400`)
}

func TestTrendsPageAndFragment(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/trends?"+fullRangeQuery)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body,
		"Tokens over time", "Tokens by source", "Cache hit rate", "Approximate cost over time",
		`data-chart="chart-tokens"`, `data-chart="chart-sources"`, `data-chart="chart-cache"`, `data-chart="chart-cost"`,
		`id="filter-bar"`,
	)

	_, body = get(t, srv.URL+"/trends?range=30d")
	wantContains(t, body, `<input type="hidden" name="range" value="30d">`)

	// Month grouping preserves the cost and cache series in fragments.
	_, body = get(t, srv.URL+"/fragments/trends?"+fullRangeQuery+"&bucket=month")
	wantContains(t, body,
		`"name":"Cache hit rate","fmt":"pct","spanGaps":true`,
		`"name":"Cost","fmt":"cost"`,
	)
	wantNotContains(t, body, `<select name="bucket"`)

	// With only unknown costs, the chart must not imply zero spending.
	_, body = get(t, srv.URL+"/fragments/trends?"+fullRangeQuery+"&source=copilot")
	wantContains(t, body, "No cost data in this range.")
	wantNotContains(t, body, `data-chart="chart-cost"`)

	// hour buckets are valid and carry the bucket span for axis padding
	_, body = get(t, srv.URL+"/fragments/trends?"+fullRangeQuery+"&bucket=hour")
	wantContains(t, body, `"span":3600`)
	_, body = get(t, srv.URL+"/trends?"+fullRangeQuery+"&bucket=hour")
	wantContains(t, body, `value="hour" checked`, `id="bucket-form"`)

	// the last 24h are always past the fixed seed dates; "today" is the
	// legacy alias for the same rolling window
	for _, rng := range []string{"24h", "today"} {
		_, body = get(t, srv.URL+"/fragments/trends?range="+rng)
		wantContains(t, body, "No usage in this range.")
	}

	status, _ = get(t, srv.URL+"/trends?range=nonsense")
	if status != http.StatusBadRequest {
		t.Fatalf("invalid range: status %d, want 400", status)
	}
	status, _ = get(t, srv.URL+"/trends?"+fullRangeQuery+"&bucket=year")
	if status != http.StatusBadRequest {
		t.Fatalf("invalid bucket: status %d, want 400", status)
	}
}

func TestCostChartDistinguishesIdleAndUnknownBuckets(t *testing.T) {
	cost := 0.25
	pts := []storage.TimeseriesPoint{
		{BucketStart: 1, Requests: 1, CostKnownCount: 1, CostTotal: &cost},
		{BucketStart: 2, Requests: 1}, // used, but no cost data
		{BucketStart: 3},              // idle, so cost is zero
		{BucketStart: 4, Requests: 1, CostEstimatedCount: 1, CostKnownCount: 1, CostTotal: &cost},
	}
	chart, ok := buildCostChart(pts, storage.BucketDay)
	if !ok || chart.Span != storage.BucketDay.SpanSeconds() {
		t.Fatalf("chart = %+v, visible = %v", chart, ok)
	}
	want := []any{cost, nil, float64(0), cost}
	if len(chart.Series) != 1 || chart.Series[0].Fmt != "cost" || chart.Series[0].SpanGaps {
		t.Fatalf("series = %+v", chart.Series)
	}
	for i, got := range chart.Series[0].Values {
		if got != want[i] {
			t.Errorf("bucket %d = %v, want %v", i, got, want[i])
		}
	}
	if _, ok := buildCostChart(pts[1:3], storage.BucketDay); ok {
		t.Fatal("unknown-only range must not show a cost chart")
	}
}

func TestCacheChartSpansUnusedBuckets(t *testing.T) {
	pts := []storage.TimeseriesPoint{
		{BucketStart: 1, InputTokens: 50, CacheReadTokens: 50},
		{BucketStart: 2},
		{BucketStart: 3, InputTokens: 100},
	}
	chart, ok := buildCacheChart(pts, storage.BucketDay)
	if !ok || len(chart.Series) != 1 || !chart.Series[0].SpanGaps {
		t.Fatalf("chart = %+v, visible = %v", chart, ok)
	}
	want := []any{float64(50), nil, float64(0)}
	for i, got := range chart.Series[0].Values {
		if got != want[i] {
			t.Errorf("bucket %d = %v, want %v", i, got, want[i])
		}
	}
}

func TestFillTimeseriesAddsZeroHours(t *testing.T) {
	start := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	pts := []storage.TimeseriesPoint{
		{BucketStart: start.UnixMilli(), Requests: 1, InputTokens: 10},
		{BucketStart: start.Add(2 * time.Hour).UnixMilli(), Requests: 1, InputTokens: 20},
	}
	got := fillTimeseries(pts, storage.Filter{From: start, To: start.Add(3 * time.Hour)}, storage.BucketHour, start.Add(4*time.Hour))
	if len(got) != 3 {
		t.Fatalf("got %d buckets, want 3: %+v", len(got), got)
	}
	if got[1].BucketStart != start.Add(time.Hour).UnixMilli() || got[1].Requests != 0 || got[1].InputTokens != 0 {
		t.Fatalf("missing hour = %+v, want a zero-valued 11:00 bucket", got[1])
	}
}

func TestBreakdownsFragment(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/fragments/breakdowns?"+fullRangeQuery)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body,
		"By source", "By provider", "By model",
		"VS Code Copilot", "OpenCode",
		"github", "openai",
		"$2.8500",
		"Cache hit", "Total tokens",
		"<th>Output</th><th>Reasoning</th><th>Cache read</th>",
		"<tr class=\"totals\">",
	)

	// copilot-only: model rows must show the cost-null contract
	_, body = get(t, srv.URL+"/fragments/breakdowns?"+fullRangeQuery+"&source=copilot")
	wantContains(t, body, "gpt-4.1", "openai", "—")
	wantNotContains(t, body, "$0.00")
}

func TestSessionsPageConversations(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/sessions?"+fullRangeQuery)
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body,
		"conv-card",
		`href="/sessions?conversation=conv-copilot"`,
		`href="/sessions?conversation=conv-opencode"`,
		"<b>12</b> requests",  // conv-copilot
		"<b>3,350</b> tokens", // conv-copilot total tokens (uncached input 1885 + cache 410)
		"cache hit 17.9%",
		"$2.8500", // opencode session reports cost
		"2 sessions",
		"sort=asc", "sort=desc", "Sort by date",
	)
	// no conversation rows without IDs in the seed → no Other cards
	wantNotContains(t, body, "Other requests")
}

func TestSessionsSortOrder(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	// asc: oldest conversation (conv-copilot, first activity at 00:09) first
	status, body := get(t, srv.URL+"/sessions?"+fullRangeQuery+"&sort=asc")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if strings.Index(body, "conversation=conv-copilot") > strings.Index(body, "conversation=conv-opencode") {
		t.Error("asc sort: conv-copilot must come before conv-opencode")
	}
	wantContains(t, body, `<input type="hidden" name="sort" value="asc">`)

	// fragment keeps sort via the query string (the filter bar is not part of the fragment)
	_, body = get(t, srv.URL+"/fragments/session-list?"+fullRangeQuery+"&sort=desc")
	if strings.Index(body, "conversation=conv-opencode") > strings.Index(body, "conversation=conv-copilot") {
		t.Error("desc sort: conv-opencode must come before conv-copilot")
	}

	status, _ = get(t, srv.URL+"/sessions?sort=sideways")
	if status != http.StatusBadRequest {
		t.Errorf("invalid sort: status %d, want 400", status)
	}
}

func TestSessionRequestsView(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/sessions?"+fullRangeQuery+"&view=requests")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body,
		"<th>Conversation</th>",
		"<th>Output</th><th>Reasoning</th><th>Cache read</th>",
		"gpt-4.1", "claude-haiku-4-5-20251001", "2026-03-01 00:19 UTC", "—",
		`title="Show this conversation's requests" href="/sessions?conversation=conv-copilot`,
		`<input type="hidden" name="view" value="requests">`,
	)
	wantNotContains(t, body, "Prev")

	// conversation drill-down narrows to that conversation's requests
	// (fragment: the page's filter dropdowns would also mention other models)
	_, body = get(t, srv.URL+"/fragments/session-list?"+fullRangeQuery+"&conversation=conv-opencode")
	wantContains(t, body, "claude-haiku-4-5-20251001", "$0.6000")
	wantNotContains(t, body, "gpt-4.1", "<th>Conversation</th>")

	// pager: 20 seeded rows, offset 15 leaves 5 and a Prev link
	_, body = get(t, srv.URL+"/fragments/session-list?"+fullRangeQuery+"&view=requests&offset=15")
	wantContains(t, body, "/fragments/session-list?offset=0", "Prev")
	wantNotContains(t, body, "Next")

	status, _ = get(t, srv.URL+"/fragments/session-list?offset=-3")
	if status != http.StatusBadRequest {
		t.Fatalf("invalid offset: status %d, want 400", status)
	}
}

func TestSessionsOtherGroupNone(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	// no seeded rows lack a conversation ID: the none filter is empty
	_, body := get(t, srv.URL+"/fragments/session-list?"+fullRangeQuery+"&conversation=none")
	wantContains(t, body, "No requests in this range.")

	// conversation filter echoes into the preset links and the clear chip
	_, body = get(t, srv.URL+"/sessions?"+fullRangeQuery+"&conversation=conv-opencode")
	wantContains(t, body, "conversation=conv-opencode", "Clear conversation filter")
}

func TestDetailPage(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/sessions/generation-details/c1")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body,
		"gpt-4.1", "trace-c1", "span-c1", "conv-copilot",
		"<dt>Cost</dt><dd>—</dd>", "Click to copy",
		`href="/sessions?range=all&conversation=conv-copilot"`,
		"Back to sessions",
	)
	if i, j := strings.Index(body, "<dt>Output tokens</dt>"), strings.Index(body, "<dt>Reasoning tokens</dt>"); i == -1 || j == -1 || j < i {
		t.Errorf("detail page: Reasoning tokens must follow Output tokens (i=%d, j=%d)", i, j)
	}

	status, body = get(t, srv.URL+"/sessions/generation-details/o1")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, "$0.1000")

	status, _ = get(t, srv.URL+"/sessions/generation-details/unknown-id")
	if status != http.StatusNotFound {
		t.Fatalf("unknown id: status %d, want 404", status)
	}
}

func TestStaticAssets(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	for _, tc := range []struct {
		path, contentType, cacheControl string
	}{
		{"/static/app.css", "text/css", "no-cache"},
		{"/static/app.js", "text/javascript", "no-cache"},
		{"/static/vendor/htmx.min.js", "text/javascript", "no-cache"},
		{"/static/vendor/hx-sse.min.js", "text/javascript", "no-cache"},
		{"/static/vendor/uplot.min.js", "text/javascript", "no-cache"},
		{"/static/vendor/uplot.min.css", "text/css", "no-cache"},
		{"/robots.txt", "text/plain", "no-cache"},
		{"/favicon.ico", "image/", "no-cache"},
		{"/site.webmanifest", "application/manifest+json", "no-cache"},
		{"/android-chrome-192x192.png", "image/png", "no-cache"},
		{"/android-chrome-512x512.png", "image/png", "no-cache"},
	} {
		resp, err := http.Get(srv.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, want 200", tc.path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, tc.contentType) {
			t.Errorf("%s: content type %q, want prefix %q", tc.path, ct, tc.contentType)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != tc.cacheControl {
			t.Errorf("%s: cache-control %q, want %q", tc.path, cc, tc.cacheControl)
		}
	}
	status, _ := get(t, srv.URL+"/static/vendor/missing.js")
	if status != http.StatusNotFound {
		t.Errorf("missing asset: status %d, want 404", status)
	}
}

func TestBadTimeParams(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, _ := get(t, srv.URL+"/?from=yesterday")
	if status != http.StatusBadRequest {
		t.Errorf("bad from: status %d, want 400", status)
	}
	status, _ = get(t, srv.URL+"/?from=2026-04-01&to=2024-01-01")
	if status != http.StatusBadRequest {
		t.Errorf("to before from: status %d, want 400", status)
	}
}
