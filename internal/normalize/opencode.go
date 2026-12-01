package normalize

import (
	"fmt"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

// openCodeStepSpan is opencode v2's native span for one model attempt; it
// carries the usage for that call. Every other opencode span (internal
// effects, HTTP handlers, LLM.stream, title generation) has no usage.
const openCodeStepSpan = "SessionStep.attempt"

// openCodeSubscriptionProviders are opencode provider IDs billed by
// subscription. They report a cost of zero for calls the plan covers.
var openCodeSubscriptionProviders = map[string]bool{
	"opencode-go":    true,
	"github-copilot": true,
}

// FromOpenCodeSpan maps an opencode v2 SessionStep.attempt span to a
// Generation. Like Copilot and Codex, opencode v2 reports input including
// cache and output including reasoning; reasoning is not exported, so
// ReasoningTokens stays nil and totals remain correct.
func FromOpenCodeSpan(resource pcommon.Map, span ptrace.Span) (Generation, bool, error) {
	if span.Name() != openCodeStepSpan {
		return Generation{}, false, nil
	}
	attrs := span.Attributes()
	if err := requireStrings(attrs, "gen_ai.provider.name", "gen_ai.request.model", "gen_ai.agent.name", "session.id"); err != nil {
		return Generation{}, true, fmt.Errorf("opencode span %q: %w", span.Name(), err)
	}
	input := attrIntPtr(attrs, "gen_ai.usage.input_tokens")
	output := attrIntPtr(attrs, "gen_ai.usage.output_tokens")
	// Attempts that failed before the provider reported usage (errors,
	// retried attempts) carry no token counts and are not billable calls.
	if input == nil && output == nil {
		return Generation{}, false, nil
	}

	id, err := DedupID(SourceOpenCode, span.TraceID().String(), span.SpanID().String())
	if err != nil {
		return Generation{}, true, fmt.Errorf("opencode span %q: %w", span.Name(), err)
	}

	start := span.StartTimestamp().AsTime().UTC()
	end := span.EndTimestamp().AsTime()
	gen := Generation{
		ID:             id,
		Timestamp:      start,
		Source:         SourceOpenCode,
		ServiceName:    serviceName(resource),
		Provider:       firstString(attrs, "gen_ai.provider.name"),
		Model:          firstString(attrs, "gen_ai.request.model"),
		ConversationID: firstString(attrs, "session.id"),
		AgentName:      firstString(attrs, "gen_ai.agent.name"),
		TraceID:        span.TraceID().String(),
		SpanID:         span.SpanID().String(),
		// The attempt also spans tool calls the model requested, so this can
		// exceed the model call itself.
		Duration:            end.Sub(start),
		InputTokens:         input,
		OutputTokens:        output,
		CacheReadTokens:     attrIntPtr(attrs, "gen_ai.usage.cache_read.input_tokens"),
		CacheCreationTokens: attrIntPtr(attrs, "gen_ai.usage.cache_creation.input_tokens"),
	}
	// Subscription providers report a cost of zero because the call is
	// covered by the plan. Leave it unknown so the pricing catalog supplies
	// the API-rate equivalent. Zero from any other provider is a free model.
	cost := attrDoublePtr(attrs, "opencode.usage.cost_usd")
	if cost != nil && !(*cost == 0 && openCodeSubscriptionProviders[gen.Provider]) {
		gen.Cost = cost
		gen.CostReportedByHarness = true
		gen.CostSource = "harness"
	}
	return gen, true, nil
}
