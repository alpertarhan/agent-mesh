package broker

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// halfFailWriter writes half of what it is given to the real journal, then fails.
type halfFailWriter struct{ f *os.File }

func (w halfFailWriter) Write(p []byte) (int, error) {
	n, _ := w.f.Write(p[:len(p)/2])
	return n, errors.New("write failed halfway")
}

func (w halfFailWriter) Close() error { return w.f.Close() }

// A write that fails halfway leaves a partial record in the file; the journal
// writer truncates back to the size before the commit, so the file is byte
// identical and the next append still reloads cleanly.
func TestJournalPartialWriteTruncatesBack(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	logPath := filepath.Join(filepath.Dir(spool), "spool.log")
	before, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	old := journalOpen
	journalOpen = func(path string) (io.WriteCloser, error) {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		return halfFailWriter{f}, nil
	}
	if _, err := b.Send("a", SendReq{To: "b", Text: "must not land"}, nil); code(err) != CodePersistence {
		t.Fatalf("half-written send: err = %v, want persistence_failed", err)
	}
	journalOpen = old
	after, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("journal changed after a failed partial write:\nbefore %q\nafter  %q", before, after)
	}
	if _, err := b.Send("a", SendReq{To: "b", Text: "lands"}, nil); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatal("state after the next append differs after reload")
	}
}
