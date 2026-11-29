package sanitizeotel

import (
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

func TestLogsRedactsAllDuplicateSensitiveAttributes(t *testing.T) {
	raw := []byte(`{"resourceLogs":[{"resource":{"attributes":[{"key":"host.name","value":{"stringValue":"secret-host"}}]},"scopeLogs":[{"logRecords":[{"attributes":[{"key":"event.name","value":{"stringValue":"codex.user_prompt"}},{"key":"thread.id","value":{"stringValue":"secret-one"}},{"key":"thread.id","value":{"stringValue":"secret-two"}},{"key":"prompt","value":{"stringValue":"secret prompt"}}]}]}]}]}`)
	logs, err := (&plog.JSONUnmarshaler{}).UnmarshalLogs(raw)
	if err != nil {
		t.Fatal(err)
	}
	Logs(logs)
	encoded, err := (&plog.JSONMarshaler{}).MarshalLogs(logs)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	for _, secret := range []string{"secret-host", "secret-one", "secret-two", "secret prompt"} {
		if strings.Contains(text, secret) {
			t.Errorf("sanitized output still contains %q", secret)
		}
	}
	if strings.Count(text, Redacted) < 3 {
		t.Errorf("sanitized output = %s", text)
	}
}

func TestTracesRedactsStatusAndAttributes(t *testing.T) {
	traces := ptrace.NewTraces()
	span := traces.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	span.Attributes().PutStr("code.file.path", "/secret/path")
	span.Status().SetMessage("secret error")
	Traces(traces)
	if got, _ := span.Attributes().Get("code.file.path"); got.Str() != Redacted {
		t.Errorf("code.file.path = %q", got.Str())
	}
	if got := span.Status().Message(); got != Redacted {
		t.Errorf("status = %q", got)
	}
}

func TestCodexLogsRedactOptInBody(t *testing.T) {
	logs := plog.NewLogs()
	record := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	record.Attributes().PutStr("event.name", "codex.tool_result")
	record.Attributes().PutStr("tool_input", "secret command")
	record.Body().SetStr("secret body")
	Logs(logs)
	encoded, err := (&plog.JSONMarshaler{}).MarshalLogs(logs)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret command", "secret body"} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("sanitized Codex log still contains %q", secret)
		}
	}
	if v, ok := record.Attributes().Get("tool_input"); !ok || v.Str() != Redacted {
		t.Error("tool_input was not redacted in place")
	}
	if got := record.Body().Str(); got != Redacted {
		t.Errorf("body = %q, want redacted", got)
	}
}

func TestOtherLogsKeepErrorButRedactToolInput(t *testing.T) {
	logs := plog.NewLogs()
	record := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	record.Attributes().PutStr("event.name", "other.event")
	record.Attributes().PutStr("error", "diagnostic")
	record.Attributes().PutStr("tool_input", "secret command")
	Logs(logs)
	v, ok := record.Attributes().Get("error")
	if !ok || v.Str() != "diagnostic" {
		t.Errorf("unrelated error attribute = %v", v)
	}
	v, ok = record.Attributes().Get("tool_input")
	if !ok || v.Str() != Redacted {
		t.Errorf("unrelated tool_input attribute = %v", v)
	}
}

func TestClaudeLogsRedactIdentity(t *testing.T) {
	logs := plog.NewLogs()
	record := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	record.Attributes().PutStr("event.name", "tool_result")
	for _, key := range []string{"organization.id", "user.account_uuid", "user.id", "tool_parameters"} {
		record.Attributes().PutStr(key, "secret")
	}
	Logs(logs)
	for _, key := range []string{"organization.id", "user.account_uuid", "user.id", "tool_parameters"} {
		v, ok := record.Attributes().Get(key)
		if !ok || v.Str() != Redacted {
			t.Errorf("%s was not redacted", key)
		}
	}
}

func TestArrayLogBodyKeepsOnlyMessage(t *testing.T) {
	logs := plog.NewLogs()
	record := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
	values := record.Body().SetEmptySlice()
	values.AppendEmpty().SetStr("cli starting")
	values.AppendEmpty().SetStr(`{"args":["run","secret prompt"]}`)
	Logs(logs)
	if got := values.At(0).Str(); got != "cli starting" {
		t.Errorf("message = %q", got)
	}
	if got := values.At(1).Str(); got != Redacted {
		t.Errorf("details = %q", got)
	}
}

func TestStructuredLogBodiesRedactDetails(t *testing.T) {
	logs := plog.NewLogs()
	records := logs.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()

	nested := records.AppendEmpty().Body().SetEmptySlice()
	nested.AppendEmpty().SetEmptyMap().PutStr("args", "secret prompt")
	nested.AppendEmpty().SetStr("secret detail")

	kv := records.AppendEmpty().Body().SetEmptyMap()
	kv.PutStr("cwd", "/secret/path")
	kv.PutEmptySlice("args").AppendEmpty().SetStr("secret prompt")

	records.AppendEmpty().Body().SetEmptyBytes().FromRaw([]byte("secret bytes"))
	records.AppendEmpty().Body().SetStr("claude_code.api_request")

	Logs(logs)
	encoded, err := (&plog.JSONMarshaler{}).MarshalLogs(logs)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	for _, secret := range []string{"secret prompt", "secret detail", "/secret/path", "c2VjcmV0IGJ5dGVz"} {
		if strings.Contains(text, secret) {
			t.Errorf("sanitized output still contains %q", secret)
		}
	}
	if got, _ := kv.Get("cwd"); got.Str() != Redacted {
		t.Errorf("map body value = %q", got.Str())
	}
	if got := records.At(3).Body().Str(); got != "claude_code.api_request" {
		t.Errorf("string body = %q, want kept", got)
	}
}

func TestToolCallIDRedacted(t *testing.T) {
	traces := ptrace.NewTraces()
	span := traces.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	span.Attributes().PutStr("gen_ai.tool.call.id", "toolu_secret")
	Traces(traces)
	if got, _ := span.Attributes().Get("gen_ai.tool.call.id"); got.Str() != Redacted {
		t.Errorf("gen_ai.tool.call.id = %q", got.Str())
	}
}
