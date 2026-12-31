// Command virgin-media-hub-exporter serves a Virgin Media Hub's status as Prometheus metrics.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/exporter"
)

func main() {
	listen := flag.String("listen-address", ":10069", "address to serve /hub and /metrics on")
	hubURL := flag.String("hub-url", "http://192.168.100.1", "the hub's address, as a URL")
	hubTimeout := flag.Duration("hub-timeout", 10*time.Second, "how long to wait for the hub; keep it under the scrape timeout")
	flag.Parse()
	if err := checkFlags(*hubURL, *hubTimeout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	// Long enough for a slow hub's error reply, and to finish a scrape on shutdown.
	grace := *hubTimeout + 5*time.Second
	server := &http.Server{
		Addr:              *listen,
		Handler:           exporter.New(*hubURL, *hubTimeout).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      grace,
		// Longer than the scrape interval, so the scraper can reuse its connection.
		IdleTimeout: 2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		stop() // a second signal stops at once
		shutdown, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			slog.Warn("shutdown cut short", "error", err)
		}
	}()

	slog.Info("listening", "address", *listen, "hub", *hubURL)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
	<-stopped
	slog.Info("stopped")
}

func checkFlags(hubURL string, hubTimeout time.Duration) error {
	u, err := url.Parse(hubURL)
	// Only a scheme and host, as the status page's path is added to it.
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("-hub-url %q isn't just an http or https address, such as http://192.168.100.1", hubURL)
	}
	if hubTimeout <= 0 {
		return fmt.Errorf("-hub-timeout %v must be more than 0", hubTimeout)
	}
	return nil
}
