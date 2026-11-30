package broker

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A journal line that does not parse ends the replay: what came before it is
// kept, it and everything after it are truncated away, and the daemon starts.
func TestJournalCorruptLineEndsReplay(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "spool.json")
	first, err := json.Marshal(journalRecord{Seq: 1, Op: "put", Box: "sessions", Key: "one", Session: &SessionInfo{ID: "one", Name: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	third, err := json.Marshal(journalRecord{Seq: 3, Op: "put", Box: "sessions", Key: "three", Session: &SessionInfo{ID: "three", Name: "three"}})
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "spool.log")
	content := string(first) + "\n" + "this is not json\n" + string(third) + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var logBuf bytes.Buffer
	oldLog := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldLog)
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatalf("a corrupt journal line kept the daemon from starting: %v", err)
	}
	if !strings.Contains(logBuf.String(), "dropping 1 record(s) after it") {
		t.Fatalf("corrupt-line log does not say what was dropped: %q", logBuf.String())
	}
	rows := b.List()
	if len(rows) != 1 || rows[0].ID != "one" {
		t.Fatalf("replay past a corrupt line: %+v", rows)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "three") || strings.Contains(string(data), "not json") {
		t.Fatalf("corrupt tail survived in the journal: %q", data)
	}
	if len(data) != 0 && string(data) != string(first)+"\n" {
		t.Fatalf("journal ends neither after the first record nor folded into the snapshot: %q", data)
	}
}
