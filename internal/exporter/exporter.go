// Package exporter serves a hub's status as Prometheus metrics.
//
// /hub scrapes the hub on each request, like a probe, and fails with a 5xx when the
// hub can't be reached or its reply can't be trusted, so the scrape's up drops.
// /metrics is about the exporter itself and keeps working while the hub doesn't.
package exporter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/hub"
	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/promtext"
)

// The page the hub's own status screen polls; it needs no login.
const statusPath = "/php/ajaxGet_device_networkstatus_data.php"

// The real reply is about 13 KiB; anything this big isn't it.
const maxReply = 1 << 20

const (
	reasonFetch  = "fetch"
	reasonRender = "render"
)

// Every reason a scrape can fail, so each counter exists from the start.
var reasons = func() []string {
	r := []string{reasonFetch}
	for _, reason := range hub.Reasons {
		r = append(r, string(reason))
	}
	return append(r, reasonRender)
}()

// Exporter scrapes one hub.
type Exporter struct {
	statusURL string
	client    *http.Client
	timeout   time.Duration
	hubSlot   chan struct{}             // one request at a time; the hub's web server is slow
	failures  map[string]*atomic.Uint64 // by reason; keys fixed at creation
}

// New returns an Exporter for the hub at hubURL, such as http://192.168.100.1,
// that gives each scrape up to timeout, including any wait for an earlier one.
func New(hubURL string, timeout time.Duration) *Exporter {
	// The hub is on the local network, so never through a proxy.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	e := &Exporter{
		statusURL: strings.TrimRight(hubURL, "/") + statusPath,
		client:    &http.Client{Transport: transport},
		timeout:   timeout,
		hubSlot:   make(chan struct{}, 1),
		failures:  map[string]*atomic.Uint64{},
	}
	for _, r := range reasons {
		e.failures[r] = &atomic.Uint64{}
	}
	return e
}

// Handler serves /hub and /metrics.
func (e *Exporter) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hub", e.serveHub)
	mux.HandleFunc("GET /metrics", e.serveMetrics)
	return mux
}

func (e *Exporter) serveHub(w http.ResponseWriter, r *http.Request) {
	// The GET route also takes HEAD, which mustn't cost a request to the hub.
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", promtext.ContentType)
		return
	}
	page, reason, err := e.scrape(r.Context())
	if err != nil {
		if r.Context().Err() != nil {
			// The scraper gave up, which says nothing about the hub.
			slog.Info("scrape abandoned", "error", err)
			return
		}
		if c := e.failures[reason]; c != nil {
			c.Add(1)
		}
		slog.Warn("scrape failed", "reason", reason, "error", err)
		code := http.StatusBadGateway
		if reason == reasonRender {
			code = http.StatusInternalServerError
		}
		http.Error(w, reason+": "+err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", promtext.ContentType)
	w.Write(page)
}

// scrape returns the hub's metrics page, or why it couldn't.
func (e *Exporter) scrape(ctx context.Context) (page []byte, reason string, err error) {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	reply, err := e.fetch(ctx)
	if err != nil {
		return nil, reasonFetch, err
	}

	status, err := hub.Parse(reply)
	if err != nil {
		var pe *hub.ParseError
		if errors.As(err, &pe) {
			return nil, string(pe.Reason), errors.New(pe.Detail)
		}
		// Parse only returns *ParseError, so this is our bug.
		return nil, reasonRender, err
	}

	var buf bytes.Buffer
	if err := writeStatus(promtext.NewWriter(&buf), status); err != nil {
		return nil, reasonRender, err
	}
	return buf.Bytes(), "", nil
}

func (e *Exporter) fetch(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.statusURL, nil)
	if err != nil {
		return nil, err
	}
	// As the hub's own page sends it: an empty form.
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	select {
	case e.hubSlot <- struct{}{}:
		defer func() { <-e.hubSlot }()
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for an earlier request to the hub: %w", ctx.Err())
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Read what's left, so the connection can be reused.
		io.Copy(io.Discard, io.LimitReader(resp.Body, maxReply))
		return nil, fmt.Errorf("hub replied %s", resp.Status)
	}
	reply, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return nil, err
	}
	if len(reply) > maxReply {
		return nil, fmt.Errorf("hub's reply is over %d bytes", maxReply)
	}
	return reply, nil
}

func (e *Exporter) serveMetrics(w http.ResponseWriter, r *http.Request) {
	var buf bytes.Buffer
	pw := promtext.NewWriter(&buf)
	pw.Family("vmhub_scrape_errors_total", promtext.Counter, "Scrapes of the hub that failed, by reason.")
	for _, reason := range reasons {
		pw.Sample(float64(e.failures[reason].Load()), promtext.Label{Name: "reason", Value: reason})
	}
	if err := pw.Err(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", promtext.ContentType)
	w.Write(buf.Bytes())
}
