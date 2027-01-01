// Package hub parses a Virgin Media Hub's network status response.
//
// The response is a bare JSON array, so every value is found by its position.
// Positions and column meanings come from the hub's own device_networkstatus page scripts.
// Every position is checked for the form it should hold, so a firmware change that
// reorders the response fails to parse rather than reporting wrong values. Event log
// entries are checked only when read, and one in an unseen form is skipped alone.
package hub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Status is one parsed network status response.
type Status struct {
	// ProvisioningState is the hub's raw state; 6 or more means online.
	ProvisioningState     int
	NetworkAccess         bool
	DOCSISVersion         string
	BootFile              string
	DownstreamMaxRate     uint64 // bit/s
	UpstreamMaxRate       uint64 // bit/s
	PrimaryDownstreamType string

	SCQAM []SCQAMChannel
	OFDM  []OFDMChannel
	ATDMA []ATDMAChannel
	OFDMA []OFDMAChannel

	eventRows [][]string // read by Events
}

// SCQAMChannel is a DOCSIS 3.0 downstream channel.
type SCQAMChannel struct {
	ID          int
	Frequency   float64 // Hz
	Power       float64 // dBmV
	SNR         float64 // dB
	RxMER       float64 // dB
	Modulation  string
	Locked      bool
	Corrected   uint64 // pre-RS errors
	Uncorrected uint64 // post-RS errors
}

// OFDMChannel is a DOCSIS 3.1 downstream channel.
type OFDMChannel struct {
	ID          int
	Power       float64 // dBmV, of the PLC
	RxMER       float64 // dB
	Modulation  string  // of the active profile
	Locked      bool
	Corrected   uint64
	Uncorrected uint64
}

// ATDMAChannel is a DOCSIS 3.0 upstream channel.
type ATDMAChannel struct {
	ID         int
	Frequency  float64 // Hz
	Power      float64 // dBmV
	Modulation string
	T1Timeouts uint64
	T2Timeouts uint64
	T3Timeouts uint64
	T4Timeouts uint64
}

// OFDMAChannel is a DOCSIS 3.1 upstream channel.
type OFDMAChannel struct {
	ID         int
	Power      float64 // dBmV
	Modulation string
	T3Timeouts uint64
	T4Timeouts uint64
}

// Event is one entry in the hub's event log.
type Event struct {
	Time     time.Time
	Priority int // DOCSIS priority, from 1 (emergency) to 8 (debug)
	Message  string
}

// Reason says which kind of check a response failed, as a metric label value.
type Reason string

const (
	// ReasonDecode means the response, or a table inside it, isn't valid JSON.
	ReasonDecode Reason = "decode"
	// ReasonShape means the response has the wrong number of fields, rows or columns.
	ReasonShape Reason = "shape"
	// ReasonValue means a value doesn't have the form its position should hold.
	ReasonValue Reason = "value"
)

// Reasons is every Reason, so callers can count each from the start.
var Reasons = []Reason{ReasonDecode, ReasonShape, ReasonValue}

// ParseError is why Parse rejected a response.
type ParseError struct {
	Reason Reason
	Detail string
}

func (e *ParseError) Error() string { return string(e.Reason) + ": " + e.Detail }

const fieldCount = 30

// The hub's own format, such as "Thu Dec 31 11:33:10 2026", with no time zone.
const eventTimeLayout = "Mon Jan _2 15:04:05 2006"

var (
	// Plain decimals only: ParseFloat alone would also take NaN, Inf and hex.
	decimal       = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	docsisVersion = regexp.MustCompile(`^\d+\.\d+$`)
	modulation    = regexp.MustCompile(`^(QAM\d+|\d+QAM)$`)
	symbolRate    = regexp.MustCompile(`^\d+ KSym/sec$`)
	fftType       = regexp.MustCompile(`^\d+K$`)
	atdmaType     = regexp.MustCompile(`^US_TYPE_[A-Z]+$`)
	ofdmaType     = regexp.MustCompile(`^OFDMA$`)
)

// Parse checks and parses a network status response. Any failed check rejects the
// whole response with a *ParseError.
func Parse(body []byte) (Status, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var fields []any
	if err := decoder.Decode(&fields); err != nil {
		return Status{}, &ParseError{ReasonDecode, err.Error()}
	}
	if decoder.More() {
		return Status{}, &ParseError{ReasonDecode, "data follows the response's array"}
	}
	if len(fields) != fieldCount {
		return Status{}, &ParseError{ReasonShape, fmt.Sprintf("response has %d fields, not %d", len(fields), fieldCount)}
	}

	p := &parser{}
	top := row{p: p, name: "response", cols: make([]string, fieldCount)}
	for i, field := range fields {
		switch v := field.(type) {
		case string:
			top.cols[i] = v
		case json.Number: // the provisioning state comes unquoted
			top.cols[i] = v.String()
		default:
			p.fail(ReasonValue, "response, position %d: %T is not a string or number", i, field)
		}
	}
	if p.err != nil {
		return Status{}, p.err
	}

	status := p.status(top)
	if p.err != nil {
		return Status{}, p.err
	}
	return status, nil
}

// parser keeps the first failed check, so parsing reads straight through.
type parser struct {
	err *ParseError
}

func (p *parser) fail(reason Reason, format string, args ...any) {
	if p.err == nil {
		p.err = &ParseError{reason, fmt.Sprintf(format, args...)}
	}
}

func (p *parser) status(top row) Status {
	// Checked though not exported, so a reorder can't slip past them.
	top.float(0)
	top.float(1)
	top.word(2)
	top.word(3)
	top.int(6)
	top.word(7)
	for _, i := range []int{10, 12, 13, 14, 16, 17, 18} {
		top.uint(i)
	}
	top.word(19)

	s := Status{
		ProvisioningState:     top.int(4),
		NetworkAccess:         top.boolean(5),
		DOCSISVersion:         top.match(8, docsisVersion, "a DOCSIS version"),
		BootFile:              top.word(9),
		DownstreamMaxRate:     top.uint(11),
		UpstreamMaxRate:       top.uint(15),
		PrimaryDownstreamType: top.word(29),
	}

	scqam := p.table(top, 20, "downstream SC-QAM", 9, 26)
	atdma := p.table(top, 21, "upstream ATDMA", 10, 25)
	events := p.table(top, 22, "event log", 3, -1)
	ofdm := p.table(top, 23, "downstream OFDM", 11, 28)
	ofdma := p.table(top, 24, "upstream OFDMA", 10, 27)

	scqamIDs := map[int]bool{}
	for _, r := range scqam {
		s.SCQAM = append(s.SCQAM, SCQAMChannel{
			ID:          r.channelID(0, scqamIDs),
			Frequency:   r.float(1),
			Power:       r.float(2),
			SNR:         r.float(3),
			Modulation:  r.match(4, modulation, "a modulation"),
			Locked:      r.locked(5),
			RxMER:       r.float(6),
			Corrected:   r.uint(7),
			Uncorrected: r.uint(8),
		})
	}
	atdmaIDs := map[int]bool{}
	for _, r := range atdma {
		r.match(3, symbolRate, "a symbol rate")
		r.match(5, atdmaType, "an ATDMA channel type")
		s.ATDMA = append(s.ATDMA, ATDMAChannel{
			ID:         r.channelID(0, atdmaIDs),
			Frequency:  r.float(1),
			Power:      r.float(2),
			Modulation: r.match(4, modulation, "a modulation"),
			T1Timeouts: r.uint(6),
			T2Timeouts: r.uint(7),
			T3Timeouts: r.uint(8),
			T4Timeouts: r.uint(9),
		})
	}
	ofdmIDs := map[int]bool{}
	for _, r := range ofdm {
		r.float(1) // channel width
		r.match(2, fftType, "an FFT size")
		r.int(3) // active subcarriers
		r.int(5) // first active subcarrier
		s.OFDM = append(s.OFDM, OFDMChannel{
			ID:          r.channelID(0, ofdmIDs),
			Modulation:  r.match(4, modulation, "a modulation"),
			Locked:      r.locked(6),
			RxMER:       r.float(7),
			Power:       r.float(8),
			Corrected:   r.uint(9),
			Uncorrected: r.uint(10),
		})
	}
	ofdmaIDs := map[int]bool{}
	for _, r := range ofdma {
		r.float(1) // channel width
		r.match(3, fftType, "an FFT size")
		r.match(5, ofdmaType, "an OFDMA channel type")
		r.int(6)   // active subcarriers
		r.float(7) // the hub's header says first active subcarrier, though it's a decimal
		s.OFDMA = append(s.OFDMA, OFDMAChannel{
			ID:         r.channelID(0, ofdmaIDs),
			Power:      r.float(2),
			Modulation: r.match(4, modulation, "a modulation"),
			T3Timeouts: r.uint(8),
			T4Timeouts: r.uint(9),
		})
	}
	for _, r := range events {
		s.eventRows = append(s.eventRows, r.cols)
	}
	return s
}

// Events checks and parses the hub's event log, newest first. Times are read in loc,
// since the hub gives none; nil means UTC.
//
// An entry that fails a check is skipped, and the rest are still returned: after a
// reboot, entries can lack a time until the hub's clock is set. skipped counts them,
// and err is the first one's *ParseError.
func (s Status) Events(loc *time.Location) (events []Event, skipped int, err error) {
	if loc == nil {
		loc = time.UTC
	}
	events = make([]Event, 0, len(s.eventRows))
	for i, cols := range s.eventRows {
		p := &parser{}
		r := row{p: p, name: fmt.Sprintf("event log row %d", i), cols: cols}
		e := Event{
			Time:     r.eventTime(0, loc),
			Priority: r.priority(1),
			Message:  r.text(2),
		}
		if p.err != nil {
			skipped++
			if err == nil {
				err = p.err
			}
			continue
		}
		events = append(events, e)
	}
	return events, skipped, err
}

// table decodes the JSON table held as a string at position field, checking each
// row's column count and, unless countField is -1, the row count the hub states.
func (p *parser) table(top row, field int, name string, cols, countField int) []row {
	var cells [][]string
	if err := json.Unmarshal([]byte(top.cols[field]), &cells); err != nil {
		p.fail(ReasonDecode, "%s (position %d): %v", name, field, err)
		return nil
	}
	if cells == nil { // "null", which isn't an empty table
		p.fail(ReasonDecode, "%s (position %d) is not an array", name, field)
		return nil
	}
	if countField >= 0 {
		if want := top.int(countField); p.err == nil && want != len(cells) {
			p.fail(ReasonShape, "%s has %d rows, but position %d says %d", name, len(cells), countField, want)
			return nil
		}
	}
	rows := make([]row, len(cells))
	for i, c := range cells {
		if len(c) != cols {
			p.fail(ReasonShape, "%s row %d has %d columns, not %d", name, i, len(c), cols)
			return nil
		}
		rows[i] = row{p: p, name: fmt.Sprintf("%s row %d", name, i), cols: c}
	}
	return rows
}

// row reads one row's columns, recording the first that has the wrong form.
type row struct {
	p    *parser
	name string
	cols []string
}

func (r row) fail(c int, want string) {
	r.p.fail(ReasonValue, "%s, position %d: %q is not %s", r.name, c, r.cols[c], want)
}

func (r row) float(c int) float64 {
	if !decimal.MatchString(r.cols[c]) {
		r.fail(c, "a number")
		return 0
	}
	v, _ := strconv.ParseFloat(r.cols[c], 64)
	return v
}

// int is for IDs, states and sizes, which are never negative.
func (r row) int(c int) int {
	v, err := strconv.ParseUint(r.cols[c], 10, 31)
	if err != nil {
		r.fail(c, "a whole number")
	}
	return int(v)
}

func (r row) uint(c int) uint64 {
	v, err := strconv.ParseUint(r.cols[c], 10, 64)
	if err != nil {
		r.fail(c, "a count")
	}
	return v
}

// channelID must be unique in its table, as each channel is its own series.
func (r row) channelID(c int, seen map[int]bool) int {
	id := r.int(c)
	if seen[id] {
		r.p.fail(ReasonValue, "%s, position %d: channel ID %q is already used by an earlier row", r.name, c, r.cols[c])
	}
	seen[id] = true
	return id
}

func (r row) match(c int, re *regexp.Regexp, want string) string {
	if !re.MatchString(r.cols[c]) {
		r.fail(c, want)
	}
	return r.cols[c]
}

// word is free text, such as a status, so the only check is that it isn't a number.
func (r row) word(c int) string {
	if decimal.MatchString(r.cols[c]) {
		r.fail(c, "text")
	}
	return r.cols[c]
}

func (r row) boolean(c int) bool {
	if r.cols[c] != "true" && r.cols[c] != "false" {
		r.fail(c, "true or false")
	}
	return r.cols[c] == "true"
}

// locked is true only for "Locked"; other text is unlocked, as the hub's wording for that is unseen.
func (r row) locked(c int) bool {
	return r.word(c) == "Locked"
}

func (r row) text(c int) string {
	if r.cols[c] == "" {
		r.fail(c, "text")
	}
	return r.cols[c]
}

func (r row) priority(c int) int {
	v := r.int(c)
	if v < 1 || v > 8 {
		r.fail(c, "a priority from 1 to 8")
	}
	return v
}

func (r row) eventTime(c int, loc *time.Location) time.Time {
	t, err := time.ParseInLocation(eventTimeLayout, strings.TrimSpace(r.cols[c]), loc)
	if err != nil {
		r.fail(c, "an event time")
	}
	return t
}
