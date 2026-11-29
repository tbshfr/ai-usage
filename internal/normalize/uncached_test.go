package normalize

import "testing"

func TestUncachedInput(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }

	// copilot reports the prompt including cached tokens: subtract them.
	g := Generation{
		Source:              SourceCopilot,
		InputTokens:         i64(1000),
		CacheReadTokens:     i64(800),
		CacheCreationTokens: i64(100),
	}
	if u := g.UncachedInput(); u == nil || *u != 100 {
		t.Errorf("copilot uncached = %v, want 100", u)
	}

	// Codex uses the same inclusive-input convention.
	c := g
	c.Source = SourceCodex
	if u := c.UncachedInput(); u == nil || *u != 100 {
		t.Errorf("codex uncached = %v, want 100", u)
	}
	c.CacheCreationTokens = i64(500)
	if u := c.UncachedInput(); u == nil || *u != 0 {
		t.Errorf("codex clamped uncached = %v, want 0", u)
	}
	c.CacheCreationTokens = i64(100)
	c.OutputTokens = i64(132)
	c.ReasoningTokens = i64(19)
	if output := c.NonReasoningOutput(); output == nil || *output != 113 {
		t.Errorf("codex non-reasoning output = %v, want 113", output)
	}
	g.OutputTokens = i64(132)
	g.ReasoningTokens = i64(19)
	if output := g.NonReasoningOutput(); output == nil || *output != 113 {
		t.Errorf("copilot non-reasoning output = %v, want 113", output)
	}

	// clamp: cache can never exceed the prompt, but guard anyway.
	g.CacheCreationTokens = i64(500)
	if u := g.UncachedInput(); u == nil || *u != 0 {
		t.Errorf("copilot clamped uncached = %v, want 0", u)
	}

	// opencode v2 also reports input including cache and output including
	// reasoning.
	o := g
	o.Source = SourceOpenCode
	o.CacheCreationTokens = i64(100)
	if u := o.UncachedInput(); u == nil || *u != 100 {
		t.Errorf("opencode uncached = %v, want 100", u)
	}
	if output := o.NonReasoningOutput(); output == nil || *output != 113 {
		t.Errorf("opencode non-reasoning output = %v, want 113", output)
	}

	// Claude Code reports separate buckets: passthrough.
	cc := Generation{
		Source:              SourceClaudeCode,
		InputTokens:         i64(136),
		CacheReadTokens:     i64(6912),
		CacheCreationTokens: i64(5),
		OutputTokens:        i64(40),
		ReasoningTokens:     i64(23),
	}
	if u := cc.UncachedInput(); u == nil || *u != 136 {
		t.Errorf("claude-code uncached = %v, want 136", u)
	}
	if output := cc.NonReasoningOutput(); output == nil || *output != 40 {
		t.Errorf("claude-code output = %v, want raw 40", output)
	}

	// nil input stays nil.
	if u := (Generation{Source: SourceCopilot}).UncachedInput(); u != nil {
		t.Errorf("nil input = %v, want nil", u)
	}
}
