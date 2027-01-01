// Command virgin-media-hub-exporter serves a Virgin Media Hub's status as Prometheus
// metrics, and can forward its event log as syslog.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	// Zone data built in, so -timezone doesn't depend on the image having it.
	_ "time/tzdata"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/exporter"
	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/syslog"
)

func main() {
	listen := flag.String("listen-address", ":10069", "address to serve /hub and /metrics on")
	hubURL := flag.String("hub-url", "http://192.168.100.1", "the hub's address, as a URL")
	hubTimeout := flag.Duration("hub-timeout", 10*time.Second, "how long to wait for the hub; keep it under the scrape timeout")
	syslogAddress := flag.String("syslog-address", "", "TCP address, such as logs:514, to send the hub's events to as syslog; empty sends none")
	syslogHostname := flag.String("syslog-hostname", "virgin-media-hub", "the hub's name in each syslog message")
	timezone := flag.String("timezone", "Europe/London", "the time zone the hub's clock is set to, as its event times give none")
	flag.Parse()
	sender, loc, err := eventsConfig(*syslogAddress, *syslogHostname, *timezone)
	if err == nil {
		err = checkFlags(*hubURL, *hubTimeout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	e := exporter.New(*hubURL, *hubTimeout)
	if sender != nil {
		e.ForwardEvents(sender, loc)
	}

	// Long enough for a slow hub's error reply, and to finish a scrape on shutdown.
	grace := *hubTimeout + 5*time.Second
	server := &http.Server{
		Addr:              *listen,
		Handler:           e.Handler(),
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
		// Its own time, as Shutdown may have used up grace waiting for a scrape.
		closing, cancelClose := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelClose()
		e.Close(closing)
	}()

	slog.Info("listening", "address", *listen, "hub", *hubURL, "syslog", *syslogAddress)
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

// eventsConfig checks the event flags, even when no address turns forwarding
// off, and returns a nil sender in that case.
func eventsConfig(address, hostname, timezone string) (*syslog.Sender, *time.Location, error) {
	if address != "" {
		host, port, err := net.SplitHostPort(address)
		n, nerr := strconv.Atoi(port)
		if err != nil || nerr != nil || host == "" || n < 1 || n > 65535 {
			return nil, nil, fmt.Errorf("-syslog-address %q isn't a host and port number, such as logs:514", address)
		}
	}
	sender, err := syslog.NewSender(address, hostname, "vmhub")
	if err != nil {
		return nil, nil, fmt.Errorf("-syslog-hostname: %w", err)
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, nil, fmt.Errorf("-timezone %q isn't a known time zone, such as Europe/London", timezone)
	}
	if address == "" {
		return nil, loc, nil
	}
	return sender, loc, nil
}
