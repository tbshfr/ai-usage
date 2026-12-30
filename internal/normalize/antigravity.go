package normalize

import (
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

func fromAntigravityLog(resource pcommon.Map, lr plog.LogRecord) (Generation, bool, error) {
	a := lr.Attributes()
	if firstString(a, "event.name") != "antigravity.generation" {
		return Generation{}, false, nil
	}
	model := firstString(a, "model")
	session := firstString(a, "session.id")
	request := firstString(a, "request_id")
	if model == "" || session == "" || request == "" {
		return Generation{}, true, ErrMissingLogIdentity
	}
	if lr.Timestamp() == 0 {
		return Generation{}, true, ErrInvalidLogTimestamp
	}
	id, err := DedupID(SourceAntigravity, "request", request)
	if err != nil {
		return Generation{}, true, err
	}
	g := Generation{
		ID:             id,
		Source:         SourceAntigravity,
		ServiceName:    serviceName(resource),
		Provider:       "google",
		Model:          model,
		ConversationID: session,
		Timestamp:      lr.Timestamp().AsTime().UTC(),
	}
	for key, dst := range map[string]**int64{
		"input_tokens":          &g.InputTokens,
		"output_tokens":         &g.OutputTokens,
		"reasoning_tokens":      &g.ReasoningTokens,
		"cache_read_tokens":     &g.CacheReadTokens,
		"cache_creation_tokens": &g.CacheCreationTokens,
	} {
		*dst, err = checkedTokenAttr(a, key)
		if err != nil {
			return Generation{}, true, err
		}
	}
	if g.InputTokens == nil || g.OutputTokens == nil {
		return Generation{}, true, ErrInvalidTokenAttr
	}
	// Antigravity excludes cache from input but includes thinking in output.
	if g.ReasoningTokens != nil {
		if *g.ReasoningTokens > *g.OutputTokens {
			return Generation{}, true, ErrInvalidTokenAttr
		}
		*g.OutputTokens -= *g.ReasoningTokens
	}
	return g, true, nil
}
