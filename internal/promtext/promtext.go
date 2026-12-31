// Package promtext writes metrics in the Prometheus text exposition format, version 0.0.4.
//
// It covers only what this exporter needs: gauges and counters with labels.
// See https://prometheus.io/docs/instrumenting/exposition_formats/.
package promtext

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ContentType is the media type to serve the output with.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// Type is a metric family's type.
type Type string

const (
	// Gauge is a value that can go up and down.
	Gauge Type = "gauge"
	// Counter is a value that only goes up, except when its source restarts.
	Counter Type = "counter"
)

// Label is one label of a sample.
type Label struct {
	Name, Value string
}

// Writer writes metric families in order, each followed by its samples.
// It refuses output Prometheus would reject, such as a bad name or a repeated
// series. The first error is kept, and later writes do nothing.
//
// Output before a refusal has already been written, so write to a buffer and
// serve it only if Err is nil; Prometheus accepts a page that stops early.
type Writer struct {
	w        io.Writer
	err      error
	family   string
	families map[string]bool
	series   map[string]bool
}

// NewWriter returns a Writer that writes to w.
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w, families: map[string]bool{}, series: map[string]bool{}}
}

// Family starts a metric family, which the following samples belong to.
func (w *Writer) Family(name string, typ Type, help string) {
	switch {
	case !metricName.MatchString(name):
		w.fail("metric name %q is invalid", name)
	case typ != Gauge && typ != Counter:
		w.fail("%s has unsupported type %q", name, typ)
	case w.families[name]:
		w.fail("%s is written twice", name)
	case !utf8.ValidString(help):
		w.fail("%s has help text that isn't UTF-8", name)
	}
	if w.err != nil {
		return
	}
	w.families[name] = true
	w.family = name
	w.write("# HELP " + name + " " + helpEscaper.Replace(help) + "\n" +
		"# TYPE " + name + " " + string(typ) + "\n")
}

// Sample writes one sample of the current family. Values are float64, as
// Prometheus stores them, so whole numbers above 2^53 lose precision.
func (w *Writer) Sample(value float64, labels ...Label) {
	if w.err != nil {
		return
	}
	if w.family == "" {
		w.fail("sample written before any family")
		return
	}

	var b strings.Builder
	b.WriteString(w.family)
	for i, l := range labels {
		if !labelName.MatchString(l.Name) {
			w.fail("%s has invalid label name %q", w.family, l.Name)
			return
		}
		if !utf8.ValidString(l.Value) {
			w.fail("%s has label %s with a value that isn't UTF-8", w.family, l.Name)
			return
		}
		for _, earlier := range labels[:i] {
			if earlier.Name == l.Name {
				w.fail("%s has label %s twice", w.family, l.Name)
				return
			}
		}
		if i == 0 {
			b.WriteByte('{')
		} else {
			b.WriteByte(',')
		}
		b.WriteString(l.Name)
		b.WriteString(`="`)
		b.WriteString(labelEscaper.Replace(l.Value))
		b.WriteByte('"')
	}
	if len(labels) > 0 {
		b.WriteByte('}')
	}

	series := b.String()
	if w.series[series] {
		w.fail("%s is written twice", series)
		return
	}
	w.series[series] = true
	w.write(series + " " + strconv.FormatFloat(value, 'g', -1, 64) + "\n")
}

// Err is the first error, from writing or from refused output, if any.
func (w *Writer) Err() error {
	return w.err
}

func (w *Writer) fail(format string, args ...any) {
	if w.err == nil {
		w.err = fmt.Errorf(format, args...)
	}
}

func (w *Writer) write(s string) {
	if w.err == nil {
		_, w.err = io.WriteString(w.w, s)
	}
}

var (
	metricName = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	// Names starting with __ are reserved for Prometheus itself.
	labelName    = regexp.MustCompile(`^([a-zA-Z]|_[a-zA-Z0-9])[a-zA-Z0-9_]*$`)
	helpEscaper  = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	labelEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
)
