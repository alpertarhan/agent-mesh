package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const keepRecords = 10000

type side string

const (
	local  side = "local"
	remote side = "remote"
)

var sides = []side{local, remote}

func (s side) other() side {
	if s == local {
		return remote
	}
	return local
}

type endpoints struct {
	Target       string `json:"ssh_target"`
	LocalLabel   string `json:"local_label"`
	RemoteLabel  string `json:"remote_label"`
	LocalSocket  string `json:"local_socket"`
	RemoteSocket string `json:"remote_socket"`
}

func (e endpoints) label(s side) string {
	if s == local {
		return e.LocalLabel
	}
	return e.RemoteLabel
}

type state struct {
	Schema    int       `json:"schema"`
	Instance  string    `json:"instance"`
	Endpoints endpoints `json:"endpoints"`
	Rows      []*row    `json:"rows"`
}

type row struct {
	Origin  side   `json:"origin"`
	Real    string `json:"real"`
	Session string `json:"session"`
	Wish    string `json:"wish"`
	Name    string `json:"name"`
	State   string `json:"state"`
	Cwd     string `json:"cwd"`
	Retired bool   `json:"retired"`

	conn         *client
	retry        time.Time
	head         string
	headSince    time.Time
	missingSince time.Time
	verifyAt     time.Time
	gone         bool
}

var instanceName = regexp.MustCompile(`^[a-zA-Z0-9]{1,64}$`)

func (s *state) prefix(origin side) string {
	return "bridge/" + s.Instance + "/" + s.Endpoints.label(origin) + "/"
}

func (s *state) newRow(origin side, name string) *row {
	return &row{Origin: origin, Real: name, Session: s.prefix(origin) + name, Wish: s.Endpoints.label(origin) + "-" + name}
}

type store struct {
	state
	dir     string
	journal *os.File
	index   map[key]record
	keep    int
	records []record
}

func decode(data []byte, dst any) error {
	if !utf8.Valid(data) || !json.Valid(data) {
		return errors.New("invalid JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func readState(dir string, ep endpoints) (*state, error) {
	f, err := privateFile(filepath.Join(dir, "state.json"), os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(filepath.Join(dir, "journal.jsonl")); !errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("missing state.json for existing journal")
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer closeResource(f)
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	var s state
	if err := decode(data, &s); err != nil {
		return nil, fmt.Errorf("state.json: %w", err)
	}
	if s.Schema != 1 || !instanceName.MatchString(s.Instance) || s.Rows == nil {
		return nil, errors.New("invalid or unsupported state.json schema")
	}
	if ep.RemoteSocket == "" {
		ep.RemoteSocket = s.Endpoints.RemoteSocket
	}
	if s.Endpoints != ep {
		return nil, errors.New("state directory belongs to different endpoints")
	}
	seen := map[string]bool{}
	for _, r := range s.Rows {
		if r == nil || r.Origin != local && r.Origin != remote || !agentName.MatchString(r.Real) {
			return nil, errors.New("invalid state row")
		}
		want := s.newRow(r.Origin, r.Real)
		_, valid := rank[r.State]
		if r.Session != want.Session || r.Wish != want.Wish || seen[r.Session] || !valid ||
			r.Name != "" && !agentName.MatchString(r.Name) {
			return nil, errors.New("inconsistent state row")
		}
		seen[r.Session] = true
	}
	return &s, nil
}

func openStore(dir string, ep endpoints) (*store, error) {
	st, err := readState(dir, ep)
	if err != nil {
		return nil, err
	}
	s := &store{dir: dir, index: map[key]record{}, keep: keepRecords}
	if st == nil {
		s.state = state{Schema: 1, Instance: rand.Text(), Endpoints: ep, Rows: []*row{}}
		if err := s.save(); err != nil {
			return nil, err
		}
	} else {
		s.state = *st
	}
	if err := s.loadJournal(); err != nil {
		if s.journal != nil {
			closeResource(s.journal)
		}
		return nil, fmt.Errorf("journal.jsonl: %w", err)
	}
	return s, nil
}

func (s *store) save() error {
	data, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	return s.replace("state.json", append(data, '\n'))
}

func (s *store) syncDir() error {
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer closeResource(dir)
	return dir.Sync()
}

func (s *store) replace(name string, data []byte) error {
	tmp, err := os.CreateTemp(s.dir, ".write-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), filepath.Join(s.dir, name)); err != nil {
		return err
	}
	return s.syncDir()
}

type key struct {
	side side
	id   string
}

// IDs are indexed by daemon. Origin and SenderSession identify the author
// of the translated message for own-ID follow-ups, even after a rename.
type record struct {
	Kind          string    `json:"kind"`
	Time          time.Time `json:"time"`
	Origin        side      `json:"origin,omitempty"`
	SenderSession string    `json:"sender_session,omitempty"`
	LocalID       string    `json:"local_id,omitempty"`
	RemoteID      string    `json:"remote_id,omitempty"`
	Side          side      `json:"side,omitempty"`
	SourceID      string    `json:"source_id,omitempty"`
	Outcome       string    `json:"outcome,omitempty"`
	BounceID      string    `json:"bounce_id,omitempty"`
}

func (r record) translate(from side) string {
	if from == local {
		return r.RemoteID
	}
	return r.LocalID
}

func (s *store) add(r record, persist bool) error {
	if r.Time.IsZero() {
		return errors.New("missing record time")
	}
	var a, b key
	switch r.Kind {
	case "map":
		name, ok := strings.CutPrefix(r.SenderSession, s.prefix(r.Origin))
		if r.Origin != local && r.Origin != remote || !ok || !agentName.MatchString(name) {
			return errors.New("invalid map sender")
		}
		if r.LocalID == "" || r.RemoteID == "" || r.Side != "" || r.SourceID != "" || r.Outcome != "" || r.BounceID != "" {
			return errors.New("invalid map record")
		}
		a, b = key{side: local, id: r.LocalID}, key{side: remote, id: r.RemoteID}
	case "done":
		if r.Origin != "" || r.SenderSession != "" || r.LocalID != "" || r.RemoteID != "" || r.Side != local && r.Side != remote ||
			r.SourceID == "" || r.Outcome == "" || r.SourceID == r.BounceID {
			return errors.New("invalid done record")
		}
		a, b = key{side: r.Side, id: r.SourceID}, key{side: r.Side, id: r.BounceID}
	default:
		return errors.New("unknown record kind")
	}
	for _, k := range []key{a, b} {
		if k.id == "" {
			continue
		}
		if old, ok := s.index[k]; ok {
			old.Time = r.Time
			if old != r {
				return errors.New("contradictory journal entries")
			}
		}
	}
	if persist {
		if err := json.NewEncoder(s.journal).Encode(r); err != nil {
			return err
		}
		if err := s.journal.Sync(); err != nil {
			return err
		}
	}
	s.records = append(s.records, r)
	s.index[a] = r
	if b.id != "" {
		s.index[b] = r
	}
	return nil
}

func (s *store) append(r record) error {
	r.Time = time.Now().UTC()
	if err := s.add(r, true); err != nil {
		return err
	}
	if len(s.records) > 2*s.keep {
		return s.compact()
	}
	return nil
}

// Rebuild both indexes together. Replaying the tail also handles duplicate
// records whose first occurrence is no longer in the retained window.
func (s *store) retainRecent() error {
	if len(s.records) <= s.keep {
		return nil
	}
	tail := s.records[len(s.records)-s.keep:]
	s.records = make([]record, 0, s.keep)
	clear(s.index)
	for _, r := range tail {
		if err := s.add(r, false); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) compact() error {
	if err := s.retainRecent(); err != nil {
		return err
	}
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	for _, r := range s.records {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	if err := s.replace("journal.jsonl", data.Bytes()); err != nil {
		return err
	}
	next, err := privateFile(s.journal.Name(), os.O_WRONLY|os.O_APPEND)
	if err != nil {
		return err
	}
	old := s.journal
	s.journal = next
	return old.Close()
}

func (s *store) loadJournal() error {
	path := filepath.Join(s.dir, "journal.jsonl")
	f, err := privateFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND)
	if err != nil {
		return err
	}
	s.journal = f
	reader := bufio.NewReaderSize(f, 64<<10)
	var offset int64
	var count int
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) {
			if len(line) > 0 {
				if err := f.Truncate(offset); err != nil {
					return err
				}
			}
			break
		}
		if err != nil {
			return err
		}
		var r record
		if err := decode(line, &r); err != nil {
			return fmt.Errorf("offset %d: %w", offset, err)
		}
		if err := s.add(r, false); err != nil {
			return fmt.Errorf("offset %d: %w", offset, err)
		}
		count++
		offset += int64(len(line))
		// Do not rewrite anything until every complete line has been checked.
		if len(s.records) > 2*s.keep {
			if err := s.retainRecent(); err != nil {
				return err
			}
		}
	}
	if count > s.keep {
		return s.compact()
	}
	// Also cover a complete append left by a crash just before Sync.
	if err := f.Sync(); err != nil {
		return err
	}
	return s.syncDir()
}
