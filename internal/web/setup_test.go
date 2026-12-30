package web

import (
	"net/http"
	"testing"
)

func TestSetupPageDefaultsToFirstAgent(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/settings/setup")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	wantContains(t, body, `<a href="/settings/setup" data-label="Client setup" aria-current="page">Client setup</a>`)
	wantContains(t, body, `<a class="tab active" data-label="Claude Code" href="/settings/setup?agent=claude-code" aria-current="page">Claude Code</a>`)
	wantContains(t, body, `"CLAUDE_CODE_ENABLE_TELEMETRY": "1"`, `href="/sessions?source=claude-code&amp;view=requests"`)
	for _, agent := range setupAgents {
		wantContains(t, body, `href="/settings/setup?agent=`+agent+`"`)
	}
}

func TestSetupPageRendersEveryAgent(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	want := map[string]string{
		"antigravity": "/integrations/antigravity.py",
		"claude-code": `~/.claude/settings.json`,
		"codex":       `<span data-endpoint>http://127.0.0.1:4318</span>/v1/logs`,
		"opencode":    `opencode service set env OTEL_EXPORTER_OTLP_ENDPOINT '<span data-endpoint>http://127.0.0.1:4318</span>'`,
		"copilot":     `"github.copilot.chat.otel.otlpEndpoint": "<span data-endpoint>http://127.0.0.1:4318</span>"`,
	}
	for _, agent := range setupAgents {
		status, body := get(t, srv.URL+"/settings/setup?agent="+agent)
		if status != http.StatusOK {
			t.Fatalf("%s: status %d", agent, status)
		}
		wantContains(t, body, want[agent], `id="setup-receiver"`, `data-copy-snippet`)
		wantContains(t, body, `href="/settings/setup?agent=`+agent+`" aria-current="page"`)
	}
	if len(want) != len(setupAgents) {
		t.Fatalf("test covers %d agents, page lists %d", len(want), len(setupAgents))
	}
}

func TestSetupPageRejectsUnknownAgent(t *testing.T) {
	srv := newServer(t)
	defer srv.Close()
	status, body := get(t, srv.URL+"/settings/setup?agent=<script>")
	if status != http.StatusBadRequest {
		t.Fatalf("status %d", status)
	}
	wantNotContains(t, body, "<script>")
}
