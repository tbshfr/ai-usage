package pricing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tbshfr/ai-usage/internal/normalize"
	"github.com/tbshfr/ai-usage/internal/storage"
)

const catalogURL = "https://openrouter.ai/api/v1/models"
const cacheTTL = 24 * time.Hour
const retryDelay = 5 * time.Minute

// Service owns a single worker. Notify is safe to call concurrently after commits.
// Construction makes no network requests; Run resumes queued pricing at startup.
type Service struct {
	db            *sql.DB
	logger        *slog.Logger
	notify        func()
	wake          chan struct{}
	client        *http.Client
	url           string
	now           func() time.Time
	retryDelay    time.Duration
	manual        map[string]manualPrice
	catalog       catalog
	fetched       time.Time
	retryAt       time.Time
	retryEarly    bool
	missingModels map[string]bool
	loaded        bool
	backfillDone  bool
}

func New(db *sql.DB, logger *slog.Logger, notify func()) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	manual, err := parseManualPrices(manualPricesJSON)
	if err != nil {
		panic(fmt.Sprintf("invalid bundled manual prices: %v", err))
	}
	return &Service{manual: manual, db: db, logger: logger, notify: notify, wake: make(chan struct{}, 1), client: &http.Client{Timeout: 10 * time.Second}, url: catalogURL, now: time.Now, retryDelay: retryDelay}
}

func (s *Service) Notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) Run(ctx context.Context) {
	// Recover queued rows after a restart while leaving an empty database idle.
	if pending, err := storage.HasPendingPricing(ctx, s.db); err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("check pending pricing at startup", "error", err)
		}
	} else if pending {
		s.Notify()
	}
	var retryTimer *time.Timer
	var retry <-chan time.Time
	defer func() {
		if retryTimer != nil {
			retryTimer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-retry:
			retry = nil
			s.Notify()
		case <-s.wake:
			if err := s.process(ctx); err != nil && ctx.Err() == nil {
				s.logger.Warn("pricing enrichment failed", "error", err)
			}
			if retryTimer != nil {
				retryTimer.Stop()
				retryTimer = nil
				retry = nil
			}
			// Cold-cache failures leave rows pending. An early refresh can
			// fail after the triggering rows have already left the queue.
			if ctx.Err() == nil && !s.retryAt.IsZero() {
				retryNeeded := s.retryEarly
				if len(s.catalog) == 0 {
					pending, err := storage.HasPendingPricing(ctx, s.db)
					if err != nil {
						s.logger.Warn("check pending pricing for retry", "error", err)
					}
					retryNeeded = pending
				}
				if retryNeeded {
					retryTimer = time.NewTimer(s.retryAt.Sub(s.now()))
					retry = retryTimer.C
				}
			}
		}
	}
}

func (s *Service) refresh(ctx context.Context, maxAge time.Duration) error {
	if !s.loaded {
		body, fetched, err := storage.PricingCatalog(ctx, s.db)
		if err != nil {
			return err
		}
		if body != "" {
			if err := json.Unmarshal([]byte(body), &s.catalog); err != nil {
				return fmt.Errorf("read cached prices: %w", err)
			}
			s.fetched = fetched
		}
		s.loaded = true
	}
	now := s.now()
	if (!s.fetched.IsZero() && now.Before(s.fetched.Add(maxAge))) || now.Before(s.retryAt) {
		return nil
	}
	// Failure cooldown also coalesces failed requests during an outage.
	s.retryAt = now.Add(s.retryDelay)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("catalog HTTP status %d", resp.StatusCode)
	}
	const maxBody = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(body) > maxBody {
		return fmt.Errorf("catalog exceeds size limit")
	}
	prices, err := parseCatalog(body)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(prices)
	if err != nil {
		return err
	}
	fetched := s.now().UTC()
	if err := storage.SavePricingCatalog(ctx, s.db, string(encoded), fetched); err != nil {
		return err
	}
	s.catalog, s.fetched, s.retryAt = prices, fetched, time.Time{}
	s.backfillDone = false
	s.missingModels = nil
	return nil
}

// enrich also reports a missing model price. Incomplete usage or invalid
// rates alone should not trigger a catalog request.
func (s *Service) enrich(g normalize.Generation) (normalize.Generation, bool) {
	if g.CostReportedByHarness {
		return g, false
	}
	if freeModel(g.Model) {
		zero := 0.0
		g.Cost, g.CostSource = &zero, "free"
		return g, false
	}
	original := g
	origin := "openrouter"
	var r rates
	if g.PricingRates != "" {
		if g.CostSource == "manual" {
			origin = "manual"
		}
		// Existing estimates retain their original rates when telemetry is enriched.
		if json.Unmarshal([]byte(g.PricingRates), &r) != nil {
			return g, false
		}
	} else {
		id, matched, ok := s.catalog.match(g.Model)
		stamp := s.fetched
		if !ok {
			id = strings.TrimSpace(g.Model)
			manual, found := s.manual[id]
			if !found {
				return g, id != ""
			}
			matched, stamp, origin = manual.Rates, manual.UpdatedAt, "manual"
		}
		r = matched
		g.PricingModelID = id
		g.PricingFetchedAt = &stamp
		encoded, _ := json.Marshal(r)
		g.PricingRates = string(encoded)
	}
	if cost := estimate(g, r); cost != nil {
		g.Cost, g.CostSource = cost, origin
	} else {
		return original, false
	}
	return g, false
}

func (s *Service) refreshOrUseCache(ctx context.Context, maxAge time.Duration) error {
	if err := s.refresh(ctx, maxAge); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.logger.Warn("pricing catalog unavailable; using cached prices when available", "error", err)
	}
	return nil
}

func (s *Service) process(ctx context.Context) error {
	// Give a failed early refresh one automatic retry. Further failures
	// with a usable cache wait for another miss or normal expiration.
	maxAge := cacheTTL
	if s.retryEarly && !s.now().Before(s.retryAt) {
		s.retryEarly = false
		maxAge = s.retryDelay
	}
	if err := s.refreshOrUseCache(ctx, maxAge); err != nil {
		return err
	}
	changed := false
	missingPrice := false
	defer func() {
		if changed && s.notify != nil {
			s.notify()
		}
	}()
	after := ""
	for {
		gens, err := storage.PendingPricing(ctx, s.db, after)
		if err != nil {
			return err
		}
		if len(gens) == 0 {
			break
		}
		for _, g := range gens {
			after = g.ID
			enriched, missing := s.enrich(g)
			if missing && g.InputTokens != nil && g.OutputTokens != nil && !s.missingModels[strings.TrimSpace(g.Model)] {
				missingPrice = true
			}
			// A cold-cache outage needs a retry even without more telemetry.
			if len(s.catalog) == 0 && enriched.Cost == nil {
				continue
			}
			updated, err := storage.ApplyPricing(ctx, s.db, enriched)
			if err != nil {
				return err
			}
			changed = changed || updated
		}
	}
	// Coalesce misses across all pages. The persisted fetch time throttles
	// successful refreshes across restarts, and retryAt throttles failures.
	// Backfill includes the requests that triggered this refresh.
	if missingPrice && len(s.catalog) > 0 {
		if err := s.refreshOrUseCache(ctx, s.retryDelay); err != nil {
			return err
		}
		s.retryEarly = !s.retryAt.IsZero()
	}
	if !s.backfillDone && !s.fetched.IsZero() && s.now().Before(s.fetched.Add(cacheTTL)) {
		updated, err := s.backfill(ctx)
		changed = changed || updated
		if err != nil {
			return err
		}
	}
	return nil
}
