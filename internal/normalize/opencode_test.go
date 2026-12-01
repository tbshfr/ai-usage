package normalize

import (
	"testing"
)

func openCodeGens(t *testing.T, path string) (gens []Generation, skipped int) {
	t.Helper()
	for _, ns := range loadSpans(t, path) {
		gen, ok, err := FromOpenCodeSpan(ns.resource, ns.span)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			skipped++
			continue
		}
		gens = append(gens, gen)
	}
	return gens, skipped
}

func TestFromOpenCodeSpanFixtures(t *testing.T) {
	t.Run("traces-steps", func(t *testing.T) {
		// Two model attempts (tool call, then answer); title generation,
		// LLM.stream, and internal spans carry no usage.
		gens, skipped := openCodeGens(t, "../../testdata/opencode/traces-steps.json")
		if len(gens) != 2 || skipped != 14 {
			t.Fatalf("gens=%d skipped=%d, want 2/14", len(gens), skipped)
		}
		gen := gens[0]
		if gen.Source != SourceOpenCode || gen.ServiceName != "opencode" {
			t.Errorf("source/service = %q/%q", gen.Source, gen.ServiceName)
		}
		if gen.Provider != "openrouter" || gen.Model != "~anthropic/claude-haiku-latest" {
			t.Errorf("provider/model = %q/%q", gen.Provider, gen.Model)
		}
		if gen.AgentName != "build" {
			t.Errorf("agent = %q", gen.AgentName)
		}
		if gen.ConversationID == "" || gen.ConversationID != gens[1].ConversationID {
			t.Errorf("conversation = %q/%q, want shared session.id", gen.ConversationID, gens[1].ConversationID)
		}
		// Input as reported includes cache: 4 uncached + 1385 read + 12150 write.
		if gen.InputTokens == nil || *gen.InputTokens != 13539 {
			t.Errorf("input = %v", gen.InputTokens)
		}
		if u := gen.UncachedInput(); u == nil || *u != 4 {
			t.Errorf("uncached input = %v, want 4", u)
		}
		if gen.OutputTokens == nil || *gen.OutputTokens != 111 {
			t.Errorf("output = %v", gen.OutputTokens)
		}
		if gen.CacheReadTokens == nil || *gen.CacheReadTokens != 1385 {
			t.Errorf("cache_read = %v", gen.CacheReadTokens)
		}
		if gen.CacheCreationTokens == nil || *gen.CacheCreationTokens != 12150 {
			t.Errorf("cache_write = %v", gen.CacheCreationTokens)
		}
		if gen.ReasoningTokens != nil {
			t.Errorf("reasoning = %v, want nil (not exported)", *gen.ReasoningTokens)
		}
		if gen.Cost == nil || *gen.Cost != 0.0015885 {
			t.Errorf("cost = %v, want 0.0015885 passthrough", gen.Cost)
		}
		if !gen.CostReportedByHarness || gen.CostSource != "harness" {
			t.Errorf("cost provenance = %v/%q, want harness", gen.CostReportedByHarness, gen.CostSource)
		}
		if gen.Duration.Milliseconds() != 1626 {
			t.Errorf("duration = %v, want 1626ms", gen.Duration)
		}
	})

	t.Run("traces-nocache", func(t *testing.T) {
		gens, _ := openCodeGens(t, "../../testdata/opencode/traces-nocache.json")
		if len(gens) != 2 {
			t.Fatalf("gens = %d, want 2", len(gens))
		}
		first, second := gens[0], gens[1]
		if first.CacheReadTokens == nil || *first.CacheReadTokens != 0 || first.CacheCreationTokens == nil || *first.CacheCreationTokens != 0 {
			t.Errorf("cache = %v/%v, want explicit 0/0", first.CacheReadTokens, first.CacheCreationTokens)
		}
		if u := first.UncachedInput(); u == nil || *u != 8366 {
			t.Errorf("uncached input = %v, want 8366", u)
		}
		if u := second.UncachedInput(); u == nil || *u != 284 {
			t.Errorf("follow-up uncached input = %v, want 284 (8476 - 8192 cache read)", u)
		}
	})

	t.Run("traces-reasoning", func(t *testing.T) {
		gens, _ := openCodeGens(t, "../../testdata/opencode/traces-reasoning.json")
		if len(gens) != 1 {
			t.Fatalf("gens = %d, want 1", len(gens))
		}
		// opencode recorded 230 text + 331 reasoning; OTel reports the sum.
		gen := gens[0]
		if gen.OutputTokens == nil || *gen.OutputTokens != 561 {
			t.Errorf("output = %v, want 561", gen.OutputTokens)
		}
		if out := gen.NonReasoningOutput(); out == nil || *out != 561 {
			t.Errorf("non-reasoning output = %v, want 561 while reasoning is unreported", out)
		}
	})

	t.Run("pb-fixture-same-id", func(t *testing.T) {
		jsonGens, _ := openCodeGens(t, "../../testdata/opencode/traces-steps.json")
		pbGens, _ := openCodeGens(t, "../../testdata/opencode/traces-steps.pb")
		if len(jsonGens) != len(pbGens) || len(pbGens) == 0 {
			t.Fatalf("json=%d pb=%d generations", len(jsonGens), len(pbGens))
		}
		for i := range jsonGens {
			if jsonGens[i].ID != pbGens[i].ID {
				t.Error("same span in JSON and protobuf encoding must produce identical dedup ID")
			}
		}
	})
}

func TestFromOpenCodeSpanSkipsAttemptWithoutUsage(t *testing.T) {
	ns := syntheticSpan(map[string]any{
		"gen_ai.provider.name": "openrouter",
		"gen_ai.request.model": "~anthropic/claude-haiku-latest",
		"gen_ai.agent.name":    "build",
	}, "opencode")
	ns.span.SetName(openCodeStepSpan)
	if _, ok, err := FromOpenCodeSpan(ns.resource, ns.span); ok || err != nil {
		t.Fatalf("ok=%v err=%v, want skipped", ok, err)
	}
}

func TestFromOpenCodeSpanZeroCost(t *testing.T) {
	for _, tc := range []struct {
		provider string
		reported bool
	}{
		{"opencode-go", false}, // subscription: estimate at API rates
		{"opencode", true},     // Zen free model: genuinely $0
	} {
		ns := syntheticSpan(map[string]any{
			"gen_ai.provider.name":       tc.provider,
			"gen_ai.request.model":       "kimi-k2.6",
			"gen_ai.agent.name":          "build",
			"session.id":                 "ses_1",
			"gen_ai.usage.input_tokens":  100,
			"gen_ai.usage.output_tokens": 10,
			"opencode.usage.cost_usd":    0.0,
		}, "opencode")
		ns.span.SetName(openCodeStepSpan)
		gen, ok, err := FromOpenCodeSpan(ns.resource, ns.span)
		if err != nil || !ok {
			t.Fatalf("%s: ok=%v err=%v", tc.provider, ok, err)
		}
		if (gen.Cost != nil) != tc.reported || gen.CostReportedByHarness != tc.reported {
			t.Errorf("%s: cost = %v/%v, want reported=%v", tc.provider, gen.Cost, gen.CostReportedByHarness, tc.reported)
		}
	}
}

func TestFromOpenCodeSpanUnreportedCost(t *testing.T) {
	ns := syntheticSpan(map[string]any{
		"gen_ai.provider.name":       "openrouter",
		"gen_ai.request.model":       "z-ai/glm-5.3",
		"gen_ai.usage.input_tokens":  100,
		"gen_ai.usage.output_tokens": 10,
	}, "opencode")
	ns.span.SetName(openCodeStepSpan)
	gen, ok, err := FromOpenCodeSpan(ns.resource, ns.span)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if gen.Cost != nil || gen.CostReportedByHarness || gen.CostSource != "" {
		t.Errorf("unreported cost = %v/%v/%q, want unset", gen.Cost, gen.CostReportedByHarness, gen.CostSource)
	}
	if gen.CacheReadTokens != nil {
		t.Errorf("cache_read = %v, want nil when unreported", *gen.CacheReadTokens)
	}
}

func TestFromOpenCodeSpanRejectsNonStringModel(t *testing.T) {
	ns := syntheticSpan(map[string]any{
		"gen_ai.provider.name":      "openrouter",
		"gen_ai.request.model":      42,
		"gen_ai.usage.input_tokens": 100,
	}, "opencode")
	ns.span.SetName(openCodeStepSpan)
	if _, ok, err := FromOpenCodeSpan(ns.resource, ns.span); !ok || err == nil {
		t.Fatalf("ok=%v err=%v, want generation error", ok, err)
	}
}

func TestFromOpenCodeSpanIgnoresV1PluginSpan(t *testing.T) {
	ns := syntheticSpan(map[string]any{
		"openinference.span.kind":    "LLM",
		"llm.system":                 "anthropic",
		"llm.model_name":             "claude-haiku-4.5",
		"llm.token_count.prompt":     10,
		"llm.token_count.completion": 5,
	}, "opencode")
	ns.span.SetName("opencode.llm")
	if _, ok, err := FromOpenCodeSpan(ns.resource, ns.span); ok || err != nil {
		t.Fatalf("ok=%v err=%v, want ignored", ok, err)
	}
}
