// Command virgin-media-hub-exporter serves a Virgin Media Hub's status as Prometheus metrics.
package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/NuclearRedeye/virgin-media-hub-exporter/internal/promtext"
)

func main() {
	listen := flag.String("listen-address", ":10069", "address to serve metrics on")
	flag.Parse()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", promtext.ContentType)
	})

	server := &http.Server{
		Addr:              *listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	slog.Info("listening", "address", *listen)
	if err := server.ListenAndServe(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
