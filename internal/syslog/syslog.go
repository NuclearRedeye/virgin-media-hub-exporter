// Package syslog sends messages as RFC 5424 syslog over TCP.
//
// Each message is framed by its length (octet counting, RFC 6587), so its text
// may hold any character, newlines included.
package syslog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

// Severity is a syslog severity, from 0 (emergency) to 7 (debug).
type Severity int

// Message is one syslog message.
type Message struct {
	Time     time.Time
	Severity Severity
	Text     string
}

// User-level messages; nothing more specific fits a device's log.
const facility = 1

// RFC 3339, with at most the 6 fractional digits RFC 5424 allows.
const timeLayout = "2006-01-02T15:04:05.999999Z07:00"

// Sender sends messages to one syslog server.
type Sender struct {
	address  string
	hostname string
	appName  string
	dialer   net.Dialer
}

// NewSender returns a Sender to the server at address, such as logs:514, that
// names the source as hostname and appName in each message's header.
func NewSender(address, hostname, appName string) (*Sender, error) {
	if err := checkHeaderField("hostname", hostname, 255); err != nil {
		return nil, err
	}
	if err := checkHeaderField("app name", appName, 48); err != nil {
		return nil, err
	}
	return &Sender{address: address, hostname: hostname, appName: appName}, nil
}

// Send sends msgs, in order, over one new connection, stopping when ctx is done.
// Nothing is sent if any message is invalid; after a failed write, the server
// may have some of them.
func (s *Sender) Send(ctx context.Context, msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	var b bytes.Buffer
	for i, m := range msgs {
		if m.Severity < 0 || m.Severity > 7 {
			return fmt.Errorf("message %d has severity %d, not 0 to 7", i, m.Severity)
		}
		if m.Time.IsZero() {
			return fmt.Errorf("message %d has no time", i)
		}
		line := s.format(m)
		b.WriteString(strconv.Itoa(len(line)))
		b.WriteByte(' ')
		b.WriteString(line)
	}

	// A connection per call: messages are rare, so there's no idle one to go stale.
	conn, err := s.dialer.DialContext(ctx, "tcp", s.address)
	if err != nil {
		return err
	}
	// A past deadline unblocks the write, whether ctx times out or is cancelled.
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	_, err = conn.Write(b.Bytes())
	stop()
	return errors.Join(err, conn.Close())
}

// format writes m with no process ID, message ID or structured data.
func (s *Sender) format(m Message) string {
	return fmt.Sprintf("<%d>1 %s %s %s - - - %s", facility*8+int(m.Severity),
		m.Time.UTC().Format(timeLayout), s.hostname, s.appName, m.Text)
}

// checkHeaderField checks v is printable ASCII with no spaces, as RFC 5424 requires,
// and isn't "-", which means unknown.
func checkHeaderField(name, v string, maxLen int) error {
	if v == "-" {
		return fmt.Errorf("syslog %s can't be -, which means unknown", name)
	}
	if v == "" || len(v) > maxLen {
		return fmt.Errorf("syslog %s %q must be 1 to %d characters", name, v, maxLen)
	}
	for _, c := range []byte(v) {
		if c < '!' || c > '~' {
			return fmt.Errorf("syslog %s %q must be printable ASCII with no spaces", name, v)
		}
	}
	return nil
}
