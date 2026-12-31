package exporter

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/promtext"
)

var update = flag.Bool("update", false, "rewrite testdata/hub.prom from the current output")

func fixture(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile("../hub/testdata/networkstatus.json")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// fakeHub serves reply to the status page, checking it's asked the way the hub's own page asks.
func fakeHub(t *testing.T, reply func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != statusPath {
			t.Errorf("hub asked %s %s", r.Method, r.URL.Path)
		}
		reply(w, r)
	}))
	t.Cleanup(hub.Close)
	return hub
}

func serving(body []byte) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) { w.Write(body) }
}

func get(t *testing.T, e *Exporter, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	e.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestHub(t *testing.T) {
	hub := fakeHub(t, serving(fixture(t)))
	rec := get(t, New(hub.URL+"/", time.Second), "/hub")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != promtext.ContentType {
		t.Errorf("Content-Type = %q", got)
	}
	if *update {
		if err := os.WriteFile("testdata/hub.prom", rec.Body.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/hub.prom")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rec.Body.Bytes(), want) {
		t.Errorf("/hub differs from testdata/hub.prom; rerun with -update and review the diff")
	}
}

// edited returns the fixture with change applied to its decoded fields.
func edited(t *testing.T, change func(fields []any)) []byte {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(fixture(t)))
	decoder.UseNumber()
	var fields []any
	if err := decoder.Decode(&fields); err != nil {
		t.Fatal(err)
	}
	change(fields)
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestHubFailures(t *testing.T) {
	tests := []struct {
		name   string
		reply  func(t *testing.T) func(http.ResponseWriter, *http.Request)
		code   int
		reason string
	}{
		{"hub errors", func(t *testing.T) func(http.ResponseWriter, *http.Request) {
			return func(w http.ResponseWriter, r *http.Request) { http.Error(w, "oops", http.StatusInternalServerError) }
		}, http.StatusBadGateway, "fetch"},
		{"hub too slow", func(t *testing.T) func(http.ResponseWriter, *http.Request) {
			return func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
			}
		}, http.StatusBadGateway, "fetch"},
		{"reply too big", func(t *testing.T) func(http.ResponseWriter, *http.Request) {
			return serving(bytes.Repeat([]byte(" "), maxReply+1))
		}, http.StatusBadGateway, "fetch"},
		{"logged-out reply", func(t *testing.T) func(http.ResponseWriter, *http.Request) {
			return serving([]byte("0"))
		}, http.StatusBadGateway, "decode"},
		{"reordered reply", func(t *testing.T) func(http.ResponseWriter, *http.Request) {
			return serving(edited(t, func(f []any) { f[20], f[21] = f[21], f[20] }))
		}, http.StatusBadGateway, "shape"},
		{"changed value", func(t *testing.T) func(http.ResponseWriter, *http.Request) {
			return serving(edited(t, func(f []any) { f[8] = "three" }))
		}, http.StatusBadGateway, "value"},
		{"duplicate channel", func(t *testing.T) func(http.ResponseWriter, *http.Request) {
			return serving(edited(t, func(f []any) {
				var rows [][]string
				json.Unmarshal([]byte(f[20].(string)), &rows)
				rows[1][0] = rows[0][0]
				table, _ := json.Marshal(rows)
				f[20] = string(table)
			}))
		}, http.StatusBadGateway, "value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub := fakeHub(t, tt.reply(t))
			e := New(hub.URL, 200*time.Millisecond)

			rec := get(t, e, "/hub")
			if rec.Code != tt.code {
				t.Errorf("status = %d, want %d", rec.Code, tt.code)
			}
			t.Log(strings.TrimSpace(rec.Body.String()))

			metrics := get(t, e, "/metrics").Body.String()
			for _, reason := range reasons {
				want := "0"
				if reason == tt.reason {
					want = "1"
				}
				line := `vmhub_scrape_errors_total{reason="` + reason + `"} ` + want + "\n"
				if !strings.Contains(metrics, line) {
					t.Errorf("/metrics lacks %q:\n%s", line, metrics)
				}
			}
		})
	}
}

func TestHubOneRequestAtATime(t *testing.T) {
	var inFlight, most atomic.Int32
	body := fixture(t)
	hub := fakeHub(t, func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		w.Write(body)
	})
	e := New(hub.URL, time.Second)

	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := get(t, e, "/hub"); rec.Code != http.StatusOK {
				t.Errorf("status = %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d requests reached the hub at once, want 1", most.Load())
	}
}

// blockingHub answers only when the request gives up, so every fetch takes the whole timeout.
func blockingHub(t *testing.T, calls *atomic.Int32) *httptest.Server {
	return fakeHub(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-r.Context().Done()
	})
}

func TestHubQueuedScrapeKeepsItsDeadline(t *testing.T) {
	var calls atomic.Int32
	e := New(blockingHub(t, &calls).URL, 100*time.Millisecond)

	start := time.Now()
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rec := get(t, e, "/hub"); rec.Code != http.StatusBadGateway {
				t.Errorf("status = %d", rec.Code)
			}
		}()
	}
	wg.Wait()
	// One timeout's worth, not two: the queued scrape's wait counts against its deadline.
	if took := time.Since(start); took > 180*time.Millisecond {
		t.Errorf("took %v", took)
	}
	if calls.Load() != 1 {
		t.Errorf("hub asked %d times, want 1", calls.Load())
	}
	if !strings.Contains(get(t, e, "/metrics").Body.String(), `vmhub_scrape_errors_total{reason="fetch"} 2`) {
		t.Error("both scrapes not counted as fetch failures")
	}
}

func TestHubHeadDoesNotAskTheHub(t *testing.T) {
	var calls atomic.Int32
	e := New(blockingHub(t, &calls).URL, time.Second)
	rec := httptest.NewRecorder()
	e.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/hub", nil))
	if rec.Code != http.StatusOK || calls.Load() != 0 {
		t.Errorf("status = %d, hub asked %d times", rec.Code, calls.Load())
	}
}

func TestHubAbandonedScrapeIsNotCounted(t *testing.T) {
	var calls atomic.Int32
	e := New(blockingHub(t, &calls).URL, time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	e.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/hub", nil).WithContext(ctx))
	if !strings.Contains(get(t, e, "/metrics").Body.String(), `vmhub_scrape_errors_total{reason="fetch"} 0`) {
		t.Error("an abandoned scrape was counted")
	}
}

func TestHubDown(t *testing.T) {
	hub := httptest.NewServer(http.NotFoundHandler())
	hub.Close()
	e := New(hub.URL, time.Second)

	if rec := get(t, e, "/hub"); rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d", rec.Code)
	}
	if !strings.Contains(get(t, e, "/metrics").Body.String(), `vmhub_scrape_errors_total{reason="fetch"} 1`) {
		t.Error("fetch failure not counted")
	}
}

func TestMetricsStartAtZero(t *testing.T) {
	rec := get(t, New("http://192.0.2.1", time.Second), "/metrics")
	want := `# HELP vmhub_scrape_errors_total Scrapes of the hub that failed, by reason.
# TYPE vmhub_scrape_errors_total counter
vmhub_scrape_errors_total{reason="fetch"} 0
vmhub_scrape_errors_total{reason="decode"} 0
vmhub_scrape_errors_total{reason="shape"} 0
vmhub_scrape_errors_total{reason="value"} 0
vmhub_scrape_errors_total{reason="render"} 0
`
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Errorf("status = %d, body:\n%s", rec.Code, rec.Body)
	}
}
