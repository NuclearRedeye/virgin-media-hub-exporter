package syslog

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// listen starts a server that reads one connection to its end, and returns its
// address and a channel that gets what it read.
func listen(t *testing.T) (string, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		b, _ := io.ReadAll(conn)
		got <- string(b)
	}()
	return ln.Addr().String(), got
}

func newSender(t *testing.T, address string) *Sender {
	t.Helper()
	s, err := NewSender(address, "superhub", "vmhub")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSend(t *testing.T) {
	address, got := listen(t)
	bst := time.FixedZone("BST", 3600)
	msgs := []Message{
		{Time: time.Date(2024, 1, 4, 11, 33, 10, 0, time.UTC), Severity: 5, Text: "First."},
		// A newline stays inside its frame; the time is sent in UTC.
		{Time: time.Date(2024, 7, 1, 12, 0, 0, 0, bst), Severity: 2, Text: "Two\nlines."},
		// Fractions to 6 digits at most, as RFC 5424 allows.
		{Time: time.Date(2024, 7, 1, 12, 0, 0, 123456789, time.UTC), Severity: 7, Text: "Fine."},
	}
	if err := newSender(t, address).Send(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}

	want := "54 <13>1 2024-01-04T11:33:10Z superhub vmhub - - - First." +
		"58 <10>1 2024-07-01T11:00:00Z superhub vmhub - - - Two\nlines." +
		"60 <15>1 2024-07-01T12:00:00.123456Z superhub vmhub - - - Fine."
	if g := <-got; g != want {
		t.Errorf("got:\n%q\nwant:\n%q", g, want)
	}
}

func TestSendRefusesBadMessages(t *testing.T) {
	when := time.Date(2024, 1, 4, 11, 33, 10, 0, time.UTC)
	tests := map[string]Message{
		"severity below 0": {Time: when, Severity: -1, Text: "x"},
		"severity above 7": {Time: when, Severity: 8, Text: "x"},
		"no time":          {Severity: 5, Text: "x"},
	}
	for name, bad := range tests {
		t.Run(name, func(t *testing.T) {
			// Nothing listens, so a refusal before dialling is the only way to pass.
			s := newSender(t, "127.0.0.1:1")
			err := s.Send(context.Background(), []Message{{Time: when, Severity: 5, Text: "ok"}, bad})
			if err == nil || !strings.HasPrefix(err.Error(), "message 1 ") {
				t.Errorf("err = %v, want a refusal of message 1", err)
			}
		})
	}
}

func TestSendEmptyDoesNotDial(t *testing.T) {
	// Nothing listens, so dialling would fail.
	if err := newSender(t, "127.0.0.1:1").Send(context.Background(), nil); err != nil {
		t.Error(err)
	}
}

func TestSendStopsWhenCancelled(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		// Accepts but never reads, then cancels once the write has had time to block.
		if conn, err := ln.Accept(); err == nil {
			t.Cleanup(func() { conn.Close() })
			time.Sleep(200 * time.Millisecond)
		}
		cancel()
	}()

	big := Message{Time: time.Now(), Severity: 5, Text: strings.Repeat("x", 16<<20)}
	done := make(chan error, 1)
	go func() { done <- newSender(t, ln.Addr().String()).Send(ctx, []Message{big}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still writing 5s after the cancel")
	}
}

func TestSendFailsWithNoServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	ln.Close()
	msg := Message{Time: time.Now(), Severity: 5, Text: "x"}
	if err := newSender(t, address).Send(context.Background(), []Message{msg}); err == nil {
		t.Error("no error")
	}
}

func TestSendStopsAtDeadline(t *testing.T) {
	// A server that accepts but never reads, so writes fill its buffers and block.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		if conn, err := ln.Accept(); err == nil {
			t.Cleanup(func() { conn.Close() })
		}
	}()

	big := Message{Time: time.Now(), Severity: 5, Text: strings.Repeat("x", 16<<20)}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := newSender(t, ln.Addr().String()).Send(ctx, []Message{big}); err == nil {
		t.Error("no error")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %v, want about 200ms", took)
	}
}

func TestNewSenderRefusesBadHeaders(t *testing.T) {
	tests := []struct{ name, hostname, appName string }{
		{"empty hostname", "", "vmhub"},
		{"hostname with a space", "super hub", "vmhub"},
		{"hostname not ASCII", "süperhub", "vmhub"},
		{"hostname too long", strings.Repeat("h", 256), "vmhub"},
		{"hostname unknown", "-", "vmhub"},
		{"empty app name", "superhub", ""},
		{"app name too long", "superhub", strings.Repeat("a", 49)},
		{"app name unknown", "superhub", "-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewSender("127.0.0.1:1", tt.hostname, tt.appName); err == nil {
				t.Error("no error")
			}
		})
	}
}
