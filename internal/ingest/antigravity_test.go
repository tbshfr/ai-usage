package ingest

import (
	"database/sql"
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
	home := t.TempDir()
	config := filepath.Join(home, ".config", "ai-usage")
	conversations := filepath.Join(home, ".gemini", "antigravity-cli", "conversations")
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
	data := []byte("\x0a" + string(rune(len(model))) + model)
	if _, err := db.Exec("INSERT INTO gen_metadata VALUES (0,?)", data); err != nil {
		t.Fatal(err)
	}
	pipeline := newStatsPipeline(t)
	srv := httptest.NewServer(NewReceiver(pipeline, nil).Handler())
	defer srv.Close()
	setEndpoint := func(path string) {
		if err := os.WriteFile(filepath.Join(config, "antigravity.json"), []byte(fmt.Sprintf(`{"endpoint":%q}`, srv.URL+path)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) {
		cmd := exec.Command(python, append([]string{"-I", "../../web/public/integrations/antigravity.py"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "NO_PROXY=127.0.0.1", "no_proxy=127.0.0.1")
		cmd.Stdin = strings.NewReader(`{"conversationId":"` + session + `"}`)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	setEndpoint("/unavailable")
	run()
	setEndpoint("/v1/logs")
	run("--flush")
	run()
	if stats := pipeline.Stats(); stats.Received != 1 || stats.Stored != 1 {
		t.Fatalf("stats: %+v", stats)
	}
	summary, err := storage.Summary(t.Context(), pipeline.db, storage.Filter{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour), Source: "antigravity", Conversation: session})
	if err != nil {
		t.Fatal(err)
	}
	if summary.InputTokens != 100 || summary.CacheReadTokens != 80 || summary.ReasoningTokens != 12 || summary.OutputTokens != 8 || summary.TotalTokens() != 200 {
		t.Fatalf("summary: %+v", summary)
	}
}
