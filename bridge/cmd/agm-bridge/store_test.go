package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func mapRecord(s *store, localID, remoteID string) record {
	return record{Kind: "map", Time: time.Now().UTC(), Origin: local, SenderSession: s.newRow(local, "alice").Session,
		LocalID: localID, RemoteID: remoteID}
}

func TestJournalRecovery(t *testing.T) {
	p := newPair(t)
	s, err := openStore(p.dir, p.ep)
	check(t, err)
	check(t, s.append(mapRecord(s, "one", "two")))
	check(t, s.append(record{Kind: "done", Side: remote, SourceID: "one", Outcome: "unmapped", BounceID: "bounce"}))
	_, err = s.journal.WriteString(`{"kind":`)
	check(t, err)
	check(t, s.journal.Close())

	s, err = openStore(p.dir, p.ep)
	check(t, err)
	if s.index[key{side: local, id: "one"}].translate(local) != "two" ||
		s.index[key{side: remote, id: "two"}].translate(remote) != "one" ||
		s.index[key{side: remote, id: "one"}].Outcome != "unmapped" ||
		s.index[key{side: remote, id: "bounce"}].SourceID != "one" {
		t.Fatalf("incorrect side-scoped index: %v", s.index)
	}
	path := s.journal.Name()
	data, err := os.ReadFile(path)
	check(t, err)
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatal("torn line not truncated")
	}
	check(t, s.journal.Close())

	line := func(r record) string {
		data, err := json.Marshal(r)
		check(t, err)
		return string(data) + "\n"
	}
	wrongSide := mapRecord(s, "a", "b")
	wrongSide.Origin = remote
	for _, bad := range []string{
		line(mapRecord(s, "one", "other")), line(mapRecord(s, "new", "bounce")), line(wrongSide),
		"corrupt\n", "{}\n",
		`{"kind":"map","time":"2026-01-01T00:00:00Z","local_id":"one","remote_id":"other"}` + "\n",
		`{"kind":"map","time":"2026-01-01T00:00:00Z","local_id":"new","remote_id":"bounce"}` + "\n",
	} {
		check(t, os.WriteFile(path, append(data, []byte(bad)...), 0600))
		if _, err := openStore(p.dir, p.ep); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestJournalCompaction(t *testing.T) {
	p := newPair(t)
	s, err := openStore(p.dir, p.ep)
	check(t, err)
	enc := json.NewEncoder(s.journal)
	for i := range 2*keepRecords + 1 {
		id := fmt.Sprint(i)
		check(t, enc.Encode(mapRecord(s, id, id)))
	}
	check(t, s.journal.Close())
	for range 2 {
		s, err = openStore(p.dir, p.ep)
		check(t, err)
		last := fmt.Sprint(2 * keepRecords)
		if len(s.index) != 2*keepRecords || s.index[key{side: local, id: "0"}].Kind != "" ||
			s.index[key{side: remote, id: last}].translate(remote) != last {
			t.Fatalf("incorrect compaction, index size %d", len(s.index))
		}
		check(t, s.journal.Close())
	}
}

func TestRuntimeJournalCompaction(t *testing.T) {
	p := newPair(t)
	s, err := openStore(p.dir, p.ep)
	check(t, err)
	s.keep = 2
	for i := range 5 {
		id := fmt.Sprint(i)
		check(t, s.append(mapRecord(s, id, "remote"+id)))
	}
	if len(s.index) != 4 || s.index[key{side: local, id: "2"}].Kind != "" {
		t.Fatalf("unbounded index: %d", len(s.index))
	}
	path := filepath.Join(p.dir, "journal.jsonl")
	data, err := os.ReadFile(path)
	check(t, err)
	if strings.Count(string(data), "\n") != 2 {
		t.Fatalf("uncompacted journal: %s", data)
	}
	check(t, s.append(record{Kind: "done", Side: local, SourceID: "next", Outcome: "loop"}))
	check(t, s.journal.Close())
	s, err = openStore(p.dir, p.ep)
	check(t, err)
	if s.index[key{side: remote, id: "remote4"}].translate(remote) != "4" ||
		s.index[key{side: local, id: "next"}].Kind != "done" {
		t.Fatal("latest IDs missing after reopen")
	}
	check(t, s.journal.Close())
}

func TestRejectWrongTargetBeforeSSH(t *testing.T) {
	p := newPair(t)
	dir := filepath.Join(filepath.Dir(p.dir), "other")
	lock, err := lockDir(dir)
	check(t, err)
	s, err := openStore(dir, p.ep)
	check(t, err)
	check(t, s.journal.Close())
	check(t, lock.Close())
	c := config{endpoints: p.ep, dir: dir, sshBin: filepath.Join(dir, "missing")}
	c.Target = "different"
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := supervise(ctx, c); err == nil || !strings.Contains(err.Error(), "different endpoints") {
		t.Fatalf("wanted endpoint mismatch, got %v", err)
	}
}

func TestEnsureLocalCreatesTrustedDirectoryBeforeLaunch(t *testing.T) {
	p := newPair(t)
	root := filepath.Dir(p.dir)
	t.Setenv("PATH", root)
	marker := filepath.Join(root, "launched")
	t.Setenv("MARKER", marker)
	script := `#!/bin/sh
echo called > "$MARKER"
[ "$1" = list ] && [ -d "${AGM_SOCKET%/*}" ] && echo ready > "$MARKER"
exit 42
`
	check(t, os.WriteFile(filepath.Join(root, "agm"), []byte(script), 0700))
	sock := filepath.Join(root, "new", "nested", "agm.sock")
	if err := ensureLocal(t.Context(), sock); err == nil {
		t.Fatal("ignored agm failure")
	}
	data, err := os.ReadFile(marker)
	check(t, err)
	if string(data) != "ready\n" {
		t.Errorf("agm ran before socket directory existed: %s", data)
	}
	check(t, os.Remove(marker))
	unsafe := filepath.Join(root, "unsafe")
	check(t, os.Mkdir(unsafe, 0700))
	check(t, os.Chmod(unsafe, 0770))
	if err := ensureLocal(t.Context(), filepath.Join(unsafe, "missing", "agm.sock")); err == nil {
		t.Fatal("accepted unsafe ancestor")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("agm ran below unsafe ancestor")
	}
	check(t, privateDir(filepath.Dir(sock)))
}

func TestTrustedAncestors(t *testing.T) {
	p := newPair(t)
	root := filepath.Dir(p.dir)
	check(t, os.Chmod(root, 0777))
	if err := ensureLocal(t.Context(), p.ep.LocalSocket); err == nil {
		t.Error("dialed through writable ancestor")
	}
	nested := filepath.Join(root, "state2", "nested", "store")
	if f, err := lockDir(nested); err == nil {
		closeResource(f)
		t.Fatal("accepted writable parent")
	}
	check(t, os.Chmod(root, 0755))
	check(t, ensureLocal(t.Context(), p.ep.LocalSocket))
	lock, err := lockDir(nested)
	check(t, err)
	check(t, lock.Close())
	for d := nested; d != root; d = filepath.Dir(d) {
		check(t, privateDir(d))
	}
}

func TestPrivateStateAndIdentity(t *testing.T) {
	p := newPair(t)
	if lock, err := lockDir(p.dir); err == nil {
		closeResource(lock)
		t.Fatal("second process acquired lock")
	}
	s, err := openStore(p.dir, p.ep)
	check(t, err)
	check(t, s.journal.Close())
	other := p.ep
	other.Target = "elsewhere"
	if _, err := openStore(p.dir, other); err == nil {
		t.Fatal("accepted different SSH target")
	}
	s.Schema++
	check(t, s.save())
	if _, err := openStore(p.dir, p.ep); err == nil {
		t.Fatal("accepted different schema")
	}
	for _, name := range []string{"state.json", "state.lock", "journal.jsonl"} {
		fi, err := os.Lstat(filepath.Join(p.dir, name))
		check(t, err)
		if fi.Mode() != 0600 {
			t.Fatalf("%s: %v", name, fi.Mode())
		}
	}
	link := filepath.Join(filepath.Dir(p.dir), "link")
	check(t, os.Symlink(p.dir, link))
	if _, err := lockDir(link); err == nil {
		t.Fatal("accepted symlink directory")
	}
	if _, err := lockDir(filepath.Join(link, "child")); err == nil {
		t.Fatal("accepted symlink parent")
	}
	unsafe := filepath.Join(p.dir, "unsafe")
	check(t, os.Mkdir(unsafe, 0700))
	check(t, os.Chmod(unsafe, 0755))
	if _, err := lockDir(unsafe); err == nil {
		t.Fatal("accepted public directory")
	}
	check(t, os.Chmod(unsafe, 0700))
	check(t, os.Symlink(filepath.Join(p.dir, "state.json"), filepath.Join(unsafe, "state.lock")))
	if _, err := lockDir(unsafe); err == nil {
		t.Fatal("accepted symlink file")
	}
}
