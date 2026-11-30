package broker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func benchBroker(b *testing.B) (*Broker, string) {
	b.Helper()
	dir := b.TempDir()
	spool := filepath.Join(dir, "spool.json")
	lim := DefaultLimits()
	lim.SendBurst = 1 << 30
	lim.SendPerMin = 1 << 30
	lim.MailboxCap = 1 << 30
	br, err := New(lim, spool)
	if err != nil {
		b.Fatal(err)
	}
	return br, dir
}

func benchState(b *testing.B, br *Broker) []string {
	b.Helper()
	ids := make([]string, 45)
	for i := range ids {
		ids[i] = fmt.Sprintf("s%02d", i)
		if err := br.Hello(SessionInfo{ID: ids[i], Name: ids[i]}, nil, false, false); err != nil {
			b.Fatal(err)
		}
	}
	body := strings.Repeat("x", 2048)
	for i := 0; i < 4096; i++ {
		from := ids[i%45]
		to := ids[(i+1)%45]
		if _, err := br.Send(from, SendReq{To: to, Text: body, RequestKey: fmt.Sprintf("k%d", i)}, nil); err != nil {
			b.Fatal(err)
		}
	}
	// Like the live spool: history, seen and send keys are full, mailboxes drained.
	for _, id := range ids {
		for {
			msgs, err := br.Take(id)
			if err != nil || len(msgs) == 0 {
				break
			}
		}
	}
	return ids
}

func dirBytes(dir string) int64 {
	var n int64
	for _, name := range []string{"spool.json", "spool.log"} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil {
			n += st.Size()
		}
	}
	return n
}

func BenchmarkSendTake(b *testing.B) {
	br, dir := benchBroker(b)
	ids := benchState(b, br)
	if st, err := os.Stat(filepath.Join(dir, "spool.json")); err == nil {
		b.Logf("snapshot bytes: %d", st.Size())
	}
	before := dirBytes(dir)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m, err := br.Send(ids[0], SendReq{To: ids[1], Text: "bench"}, nil)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := br.Take(ids[1], m.ID); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	if b.N > 0 {
		b.ReportMetric(float64(dirBytes(dir)-before)/float64(b.N), "disk_growth_bytes/op")
	}
}

func BenchmarkSendFanout(b *testing.B) {
	br, _ := benchBroker(b)
	ids := benchState(b, br)
	conns := make([]*conn, 45)
	for i := range conns {
		conns[i] = &conn{out: make(chan []byte, 1<<20), done: make(chan struct{})}
		if err := br.Hello(SessionInfo{ID: ids[1]}, conns[i], true, false); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := br.Send(ids[0], SendReq{To: ids[1], Text: strings.Repeat("y", 1024)}, nil); err != nil {
			b.Fatal(err)
		}
	}
}

type benchWatcher struct{ n int }

func (w *benchWatcher) write(v any) bool { w.n++; return true }

func BenchmarkStudioPing(b *testing.B) {
	br, _ := benchBroker(b)
	benchState(b, br)
	br.WatchStudio(&benchWatcher{})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		br.StudioPing()
	}
}
