package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// A real Hub 4 response with identifying values made up: MACs, node code, flow IDs, rates and dates.
func fixture(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile("testdata/networkstatus.json")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func london(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestParseFixture(t *testing.T) {
	s, err := Parse(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := s.Events(london(t))
	if err != nil {
		t.Fatal(err)
	}

	if s.ProvisioningState != 6 || !s.NetworkAccess || s.DOCSISVersion != "3.1" ||
		s.BootFile != "cmreg-vmdg640-xxx000-b.cm" || s.DownstreamMaxRate != 500000000 ||
		s.UpstreamMaxRate != 50000000 || s.PrimaryDownstreamType != "SC-QAM" {
		t.Errorf("scalars = %+v", s)
	}

	if len(s.SCQAM) != 30 || len(s.ATDMA) != 5 || len(s.OFDM) != 2 || len(s.OFDMA) != 1 || len(events) != 50 {
		t.Fatalf("row counts = %d, %d, %d, %d, %d", len(s.SCQAM), len(s.ATDMA), len(s.OFDM), len(s.OFDMA), len(events))
	}
	if got, want := s.SCQAM[0], (SCQAMChannel{
		ID: 4, Frequency: 163e6, Power: 4.699997, SNR: 36.609653, RxMER: 36.609653,
		Modulation: "QAM256", Locked: true,
	}); got != want {
		t.Errorf("SCQAM[0] = %+v, want %+v", got, want)
	}
	if got, want := s.OFDM[1], (OFDMChannel{
		ID: 42, Power: 12.5, RxMER: 41, Modulation: "QAM4096", Locked: true,
		Corrected: 4238282617, Uncorrected: 56417,
	}); got != want {
		t.Errorf("OFDM[1] = %+v, want %+v", got, want)
	}
	if got, want := s.ATDMA[0], (ATDMAChannel{
		ID: 2, Frequency: 43.1e6, Power: 43.770599, Modulation: "64QAM",
	}); got != want {
		t.Errorf("ATDMA[0] = %+v, want %+v", got, want)
	}
	if got, want := s.OFDMA[0], (OFDMAChannel{
		ID: 6, Power: 48.6, Modulation: "QAM128", T3Timeouts: 517,
	}); got != want {
		t.Errorf("OFDMA[0] = %+v, want %+v", got, want)
	}

	first := events[0]
	if want := time.Date(2024, 1, 4, 11, 33, 10, 0, london(t)); !first.Time.Equal(want) {
		t.Errorf("Events[0].Time = %v, want %v", first.Time, want)
	}
	if first.Priority != 6 || !strings.HasPrefix(first.Message, "CM-STATUS message sent.") {
		t.Errorf("Events[0] = %+v", first)
	}
}

func decodeFixture(t *testing.T) []any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(fixture(t)))
	decoder.UseNumber()
	var fields []any
	if err := decoder.Decode(&fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func encode(t *testing.T, fields []any) []byte {
	t.Helper()
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// edit decodes the fixture, applies change, and encodes it again.
func edit(t *testing.T, change func(fields []any)) []byte {
	t.Helper()
	fields := decodeFixture(t)
	change(fields)
	return encode(t, fields)
}

// editTable applies change to the JSON table held as a string at position field.
func editTable(t *testing.T, fields []any, field int, change func(rows [][]string) [][]string) {
	t.Helper()
	var rows [][]string
	if err := json.Unmarshal([]byte(fields[field].(string)), &rows); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(change(rows))
	if err != nil {
		t.Fatal(err)
	}
	fields[field] = string(encoded)
}

// What an outage might look like: no channels, no events, offline.
func TestParseOutage(t *testing.T) {
	body := edit(t, func(fields []any) {
		for _, f := range []int{20, 21, 22, 23, 24} {
			fields[f] = "[]"
		}
		for _, f := range []int{25, 26, 27, 28} {
			fields[f] = "0"
		}
		fields[2] = "Not Locked"
		fields[4] = json.Number("1")
	})
	s, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := s.Events(nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.ProvisioningState != 1 || len(s.SCQAM)+len(s.ATDMA)+len(s.OFDM)+len(s.OFDMA)+len(events) != 0 {
		t.Errorf("status = %+v", s)
	}
}

func TestParseUnlockedChannel(t *testing.T) {
	body := edit(t, func(fields []any) {
		editTable(t, fields, 20, func(rows [][]string) [][]string {
			rows[0][5] = "Not Locked"
			return rows
		})
	})
	s, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if s.SCQAM[0].Locked {
		t.Error("SCQAM[0] is locked")
	}
}

func TestEventsNilLocationIsUTC(t *testing.T) {
	s, err := Parse(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := s.Events(nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2024, 1, 4, 11, 33, 10, 0, time.UTC); !events[0].Time.Equal(want) {
		t.Errorf("events[0].Time = %v, want %v", events[0].Time, want)
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name   string
		body   func(t *testing.T) []byte
		reason Reason
	}{
		{"not JSON", func(t *testing.T) []byte { return []byte("<html>") }, ReasonDecode},
		{"logged-out reply", func(t *testing.T) []byte { return []byte("0") }, ReasonDecode},
		{"table not JSON", func(t *testing.T) []byte {
			return edit(t, func(f []any) { f[20] = "[[" })
		}, ReasonDecode},
		{"table null", func(t *testing.T) []byte {
			return edit(t, func(f []any) { f[22] = "null" })
		}, ReasonDecode},
		{"data after the array", func(t *testing.T) []byte {
			return append(fixture(t), []byte("<html>")...)
		}, ReasonDecode},
		{"field missing", func(t *testing.T) []byte {
			return encode(t, decodeFixture(t)[:29])
		}, ReasonShape},
		{"field added", func(t *testing.T) []byte {
			return encode(t, append(decodeFixture(t), "extra"))
		}, ReasonShape},
		{"row count mismatch", func(t *testing.T) []byte {
			return edit(t, func(f []any) { f[26] = "29" })
		}, ReasonShape},
		{"column added", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 20, func(rows [][]string) [][]string {
					rows[3] = append(rows[3], "0")
					return rows
				})
			})
		}, ReasonShape},
		{"tables swapped", func(t *testing.T) []byte {
			return edit(t, func(f []any) { f[20], f[21] = f[21], f[20] })
		}, ReasonShape},
		{"number in a lock column", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 20, func(rows [][]string) [][]string {
					rows[0][5] = "1"
					return rows
				})
			})
		}, ReasonValue},
		{"unknown modulation form", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 23, func(rows [][]string) [][]string {
					rows[0][4] = "4096-QAM"
					return rows
				})
			})
		}, ReasonValue},
		{"text in a counter", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 24, func(rows [][]string) [][]string {
					rows[0][8] = "OFDMA"
					return rows
				})
			})
		}, ReasonValue},
		{"scalars swapped", func(t *testing.T) []byte {
			return edit(t, func(f []any) { f[8], f[9] = f[9], f[8] })
		}, ReasonValue},
		{"number as boot file", func(t *testing.T) []byte {
			return edit(t, func(f []any) { f[9] = "12345" })
		}, ReasonValue},
		{"lock text as network access", func(t *testing.T) []byte {
			return edit(t, func(f []any) { f[5] = "Locked" })
		}, ReasonValue},
		{"NaN power", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 20, func(rows [][]string) [][]string {
					rows[0][2] = "NaN"
					return rows
				})
			})
		}, ReasonValue},
		{"duplicate channel ID", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 21, func(rows [][]string) [][]string {
					rows[1][0] = rows[0][0]
					return rows
				})
			})
		}, ReasonValue},
		{"negative channel ID", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 20, func(rows [][]string) [][]string {
					rows[0][0] = "-4"
					return rows
				})
			})
		}, ReasonValue},
		{"event column added", func(t *testing.T) []byte {
			return edit(t, func(f []any) {
				editTable(t, f, 22, func(rows [][]string) [][]string {
					rows[0] = append(rows[0], "x")
					return rows
				})
			})
		}, ReasonShape},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(tt.body(t))
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("err = %v, want a *ParseError", err)
			}
			t.Log(pe)
			if pe.Reason != tt.reason {
				t.Errorf("reason = %q (%v), want %q", pe.Reason, pe, tt.reason)
			}
		})
	}
}

// Event values are checked by Events, not Parse, so a bad entry can't cost the channels,
// and it's skipped alone, so it can't cost the other entries either.
func TestEventsSkipsOddEntries(t *testing.T) {
	tests := []struct {
		name   string
		change func(row []string)
	}{
		{"bad event time", func(row []string) { row[0] = "Time Not Established" }},
		{"priority out of range", func(row []string) { row[1] = "9" }},
		{"empty message", func(row []string) { row[2] = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := edit(t, func(f []any) {
				editTable(t, f, 22, func(rows [][]string) [][]string {
					tt.change(rows[3])
					return rows
				})
			})
			s, err := Parse(body)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			events, skipped, err := s.Events(time.UTC)
			var pe *ParseError
			if !errors.As(err, &pe) || pe.Reason != ReasonValue {
				t.Fatalf("Events err = %v, want a value *ParseError", err)
			}
			t.Log(pe)
			// Every other entry is kept, in order.
			whole, err := Parse(fixture(t))
			if err != nil {
				t.Fatal(err)
			}
			all, _, _ := whole.Events(time.UTC)
			if want := slices.Delete(all, 3, 4); skipped != 1 || !slices.Equal(events, want) {
				t.Errorf("got %d events, %d skipped; want the other %d, 1 skipped", len(events), skipped, len(want))
			}
		})
	}
}
