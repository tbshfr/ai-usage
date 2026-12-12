package pricing

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"

	"github.com/tbshfr/ai-usage/internal/storage"
)

// A change to either price source warrants another pass. Record completion
// only after every page succeeds. Interrupted scans restart on the next wake.
func (s *Service) backfill(ctx context.Context) (bool, error) {
	// JSON sorts map keys, so file ordering and formatting do not matter.
	manual, err := json.Marshal(s.manual)
	if err != nil {
		return false, err
	}
	hash := sha256.Sum256(manual)
	done, err := storage.PricingBackfillComplete(ctx, s.db, hash[:])
	if err != nil {
		return false, err
	}
	if done {
		s.backfillDone = true
		return false, nil
	}
	// A bare ID miss scans the catalog. Resolve each unknown model only
	// once per scan, even if it accounts for many pages of usage.
	missing := make(map[string]bool)
	changed := false
	after := ""
	for {
		gens, err := storage.MissingHistoricalCosts(ctx, s.db, after)
		if err != nil {
			return changed, err
		}
		if len(gens) == 0 {
			break
		}
		for _, g := range gens {
			after = g.ID
			model := strings.TrimSpace(g.Model)
			if missing[model] && g.PricingRates == "" {
				continue
			}
			enriched, unknown := s.enrich(g)
			if unknown {
				missing[model] = true
			}
			if enriched.Cost == nil {
				continue
			}
			updated, err := storage.ApplyPricing(ctx, s.db, enriched)
			if err != nil {
				return changed, err
			}
			changed = changed || updated
		}
	}
	if err := storage.CompletePricingBackfill(ctx, s.db, s.now(), hash[:]); err != nil {
		return changed, err
	}
	// Repeated usage of models absent from this catalog should wait for
	// normal expiration or a refresh triggered by another model.
	s.missingModels = missing
	s.backfillDone = true
	return changed, nil
}
