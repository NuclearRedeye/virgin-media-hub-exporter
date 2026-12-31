package promtext

import (
	"errors"
	"strings"
	"testing"
)

func TestWriter(t *testing.T) {
	var b strings.Builder
	w := NewWriter(&b)
	w.Family("vmhub_up", Gauge, "Whether the hub answered.")
	w.Sample(1)
	w.Family("vmhub_errors_total", Counter, "Errors, by reason.")
	w.Sample(0, Label{"reason", "fetch"})
	w.Sample(4238282617, Label{"reason", "decode"}, Label{"detail", "x"})
	w.Family("vmhub_power_dbmv", Gauge, "Power.")
	w.Sample(-3.25)
	if err := w.Err(); err != nil {
		t.Fatal(err)
	}

	want := `# HELP vmhub_up Whether the hub answered.
# TYPE vmhub_up gauge
vmhub_up 1
# HELP vmhub_errors_total Errors, by reason.
# TYPE vmhub_errors_total counter
vmhub_errors_total{reason="fetch"} 0
vmhub_errors_total{reason="decode",detail="x"} 4.238282617e+09
# HELP vmhub_power_dbmv Power.
# TYPE vmhub_power_dbmv gauge
vmhub_power_dbmv -3.25
`
	if got := b.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriterEscapes(t *testing.T) {
	var b strings.Builder
	w := NewWriter(&b)
	w.Family("vmhub_info", Gauge, "Help with a \\ and a\nnewline.")
	w.Sample(1, Label{"boot_file", "a\\b\"c\nd"})

	want := `# HELP vmhub_info Help with a \\ and a\nnewline.
# TYPE vmhub_info gauge
vmhub_info{boot_file="a\\b\"c\nd"} 1
`
	if got := b.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriterRefuses(t *testing.T) {
	const up = "# HELP vmhub_up \n# TYPE vmhub_up gauge\n"
	tests := []struct {
		name  string
		write func(w *Writer)
		want  string // output before the refusal
	}{
		{"bad metric name", func(w *Writer) { w.Family("vmhub-up", Gauge, "") }, ""},
		{"unsupported type", func(w *Writer) { w.Family("vmhub_up", Type("histogram"), "") }, ""},
		{"family twice", func(w *Writer) {
			w.Family("vmhub_up", Gauge, "")
			w.Family("vmhub_up", Gauge, "")
		}, up},
		{"help not UTF-8", func(w *Writer) { w.Family("vmhub_up", Gauge, "a\xffb") }, ""},
		{"sample before any family", func(w *Writer) { w.Sample(1) }, ""},
		{"bad label name", func(w *Writer) {
			w.Family("vmhub_up", Gauge, "")
			w.Sample(1, Label{"boot-file", "x"})
		}, up},
		{"reserved label name", func(w *Writer) {
			w.Family("vmhub_up", Gauge, "")
			w.Sample(1, Label{"__name__", "x"})
		}, up},
		{"label value not UTF-8", func(w *Writer) {
			w.Family("vmhub_up", Gauge, "")
			w.Sample(1, Label{"boot_file", "a\xffb"})
		}, up},
		{"label twice", func(w *Writer) {
			w.Family("vmhub_up", Gauge, "")
			w.Sample(1, Label{"type", "a"}, Label{"type", "b"})
		}, up},
		{"series twice", func(w *Writer) {
			w.Family("vmhub_up", Gauge, "")
			w.Sample(1, Label{"channel_id", "4"})
			w.Sample(2, Label{"channel_id", "4"})
		}, up + `vmhub_up{channel_id="4"} 1` + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			w := NewWriter(&b)
			tt.write(w)
			if w.Err() == nil {
				t.Fatal("no error")
			}
			t.Log(w.Err())
			// Nothing from the refused call or after it is written.
			w.Family("vmhub_later", Gauge, "")
			w.Sample(1)
			if got := b.String(); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

type failingWriter struct{ calls int }

func (f *failingWriter) Write(p []byte) (int, error) {
	f.calls++
	return 0, errors.New("broken pipe")
}

func TestWriterKeepsFirstError(t *testing.T) {
	f := &failingWriter{}
	w := NewWriter(f)
	w.Family("vmhub_up", Gauge, "Whether the hub answered.")
	w.Sample(1)
	if w.Err() == nil || f.calls != 1 {
		t.Errorf("err = %v after %d writes, want an error after 1", w.Err(), f.calls)
	}
}
