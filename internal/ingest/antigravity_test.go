package ingest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tbshfr/ai-usage/internal/storage"
)

func TestAntigravityStopHook(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires Python 3")
	}
	t.Run("default CLI without transcript path", func(t *testing.T) {
		testAntigravityStopHook(t, python, "")
	})
	t.Run("isolated ACP profile", func(t *testing.T) {
		testAntigravityStopHook(t, python, "transcript.jsonl")
	})
	t.Run("T3 ACP full transcript", func(t *testing.T) {
		testAntigravityStopHook(t, python, "transcript_full.jsonl")
	})
}

func testAntigravityStopHook(t *testing.T, python, transcript string) {
	home := t.TempDir()
	repo := filepath.Join(home, "example")
	if out, err := exec.Command("git", "init", "-b", "feature/details", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	config := filepath.Join(home, ".config", "ai-usage")
	appData := filepath.Join(home, ".gemini", "antigravity-cli")
	if transcript != "" {
		appData = filepath.Join(home, "Orca Data", "agy-sessions", "slot")
	}
	conversations := filepath.Join(appData, "conversations")
	for _, dir := range []string{config, conversations} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const session = "12345678-0000-4000-8000-0123456789ab"
	db, err := sql.Open("sqlite", filepath.Join(conversations, session+".db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB)"); err != nil {
		t.Fatal(err)
	}
	// Reduced agy 1.6.6 metadata: 100 uncached, 20 output (12 thinking), 80 cache hits.
	usage := "\x10\x64\x18\x14\x28\x50\x48\x0c\x5a\x03id1"
	model := "\x22" + string(rune(len(usage))) + usage + "\x9a\x01\x0dgemini-4-neon"
	// The two generation intervals are 2s and 100ms.
	model += "\x5a\x02\x08\x02\x62\x05\x10\x80\xc2\xd7\x2f"
	model += "\xaa\x01\x12Gemini Neon (High)"
	data := []byte("\x0a" + string(rune(len(model))) + model)
	if _, err := db.Exec("INSERT INTO gen_metadata VALUES (0,?)", data); err != nil {
		t.Fatal(err)
	}
	pipeline := newStatsPipeline(t)
	srv := httptest.NewServer(NewReceiver(pipeline, nil).Handler())
	defer srv.Close()
	configure := func(path string, includeGit bool) {
		if err := os.WriteFile(filepath.Join(config, "antigravity.json"), []byte(fmt.Sprintf(`{"endpoint":%q,"include_git":%t}`, srv.URL+path, includeGit)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root := session
	run := func(args ...string) {
		cmd := exec.Command(python, append([]string{"-I", "../../web/public/integrations/antigravity.py"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
		hook := map[string]string{"conversationId": session, "rootConversationId": root, "cwd": repo}
		if transcript != "" {
			hook["transcriptPath"] = filepath.Join(appData, "brain", session, ".system_generated", "logs", transcript)
		}
		payload, err := json.Marshal(hook)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = strings.NewReader(string(payload))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	configure("/unavailable", true)
	run()
	configure("/v1/logs", true)
	run("--flush")
	run()
	if stats := pipeline.Stats(); stats.Received != 1 || stats.Stored != 1 {
		t.Fatalf("stats: %+v", stats)
	}
	filter := storage.Filter{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Source: "antigravity", Conversation: session}
	calls, err := storage.RecentGenerations(t.Context(), pipeline.db, filter, storage.OrderDesc, 1, 0)
	if err != nil || len(calls) != 1 {
		t.Fatalf("calls: %v, %v", calls, err)
	}
	g := calls[0]
	if g.Duration != 2100*time.Millisecond || g.ReasoningEffort != "high" || g.AgentName != "main" ||
		g.GitRepo != "example" || g.GitBranch != "feature/details" {
		t.Fatalf("unexpected generation details: %+v", g)
	}
	summary, err := storage.Summary(t.Context(), pipeline.db, filter)
	if err != nil {
		t.Fatal(err)
	}
	if summary.InputTokens != 100 || summary.CacheReadTokens != 80 || summary.ReasoningTokens != 12 || summary.OutputTokens != 8 || summary.TotalTokens() != 200 {
		t.Fatalf("summary: %+v", summary)
	}

	// A later stop with Git disabled must not reuse the previous branch.
	configure("/v1/logs", false)
	root = "12345678-0000-4000-8000-0123456789ac"
	data = []byte(strings.Replace(string(data), "id1", "id2", 1))
	if _, err := db.Exec("INSERT INTO gen_metadata VALUES (1,?)", data); err != nil {
		t.Fatal(err)
	}
	run()
	calls, err = storage.RecentGenerations(t.Context(), pipeline.db, filter, storage.OrderDesc, 1, 0)
	if err != nil || len(calls) != 1 {
		t.Fatalf("calls: %v, %v", calls, err)
	}
	if g := calls[0]; g.AgentName != "subagent" || g.GitRepo != "" || g.GitBranch != "" {
		t.Fatalf("unexpected subagent details: %+v", g)
	}
}
