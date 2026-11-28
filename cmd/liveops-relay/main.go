package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/kinstall/kinstall/pkg/platform/audit"
	"github.com/kinstall/kinstall/pkg/platform/safefs"
)

const relayVersion = "liveops-relay/2.0.0"

// liveops-relay is the multi-zone edge relay binary (LiveOps 03.8):
// - Forwards outbound Agent control calls to upstream liveops-api / parent relay
// - Serves regional disk CAS pull-through cache with singleflight deduplication & SHA-256 verification
func main() {
	listen := flag.String("listen", "127.0.0.1:8443", "Relay HTTP listen address")
	upstream := flag.String("upstream", "http://127.0.0.1:8080", "Upstream liveops-api or parent liveops-relay URL")
	zone := flag.String("zone", "dc-a", "Network zone served by this relay")
	cacheDir := flag.String("cache-dir", defaultCacheDir(), "Regional disk CAS pull-through cache directory")
	flag.Parse()

	logger := slog.New(audit.NewRedactingHandler(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	upURL, err := url.Parse(strings.TrimRight(*upstream, "/"))
	if err != nil {
		logger.Error("invalid upstream url", "err", err)
		os.Exit(1)
	}

	cas := safefs.NewCASStore(*cacheDir, 1<<30)
	var sf singleflight.Group
	var casHits, casMisses atomic.Int64
	proxy := httputil.NewSingleHostReverseProxy(upURL)
	client := &http.Client{Timeout: 60 * time.Second}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":    "ok",
			"version":   relayVersion,
			"zone":      *zone,
			"upstream":  upURL.String(),
			"casHits":   casHits.Load(),
			"casMisses": casMisses.Load(),
		})
	})

	// Regional CAS Pull-Through Cache for /api/v1/nodes/{nodeId}/artifacts/{sha256}
	mux.HandleFunc("/api/v1/nodes/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/artifacts/") {
			parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
			sha := parts[len(parts)-1]
			if f, _, oerr := cas.Open(sha); oerr == nil {
				defer func() { _ = f.Close() }()
				casHits.Add(1)
				w.Header().Set("X-LiveOps-Relay-Cache", "HIT")
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = io.Copy(w, f)
				return
			}
			// Deduplicate concurrent upstream fetches across 500 LAN Agents via singleflight!
			_, err, _ := sf.Do(sha, func() (any, error) {
				target := upURL.String() + "/api/v1/nodes/" + url.PathEscape(parts[3]) + "/artifacts/" + url.PathEscape(sha)
				upReq, rerr := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil) // #nosec G704 -- fixed operator-configured upstream URL
				if rerr != nil {
					return nil, rerr
				}
				upReq.Header.Set("Authorization", r.Header.Get("Authorization"))
				resp, derr := client.Do(upReq) // #nosec G704 -- fixed operator-configured upstream URL
				if derr != nil {
					return nil, derr
				}
				defer func() { _ = resp.Body.Close() }()
				if resp.StatusCode != http.StatusOK {
					return nil, fmt.Errorf("upstream status %d", resp.StatusCode)
				}
				putRes, perr := cas.Put(resp.Body)
				if perr != nil {
					return nil, perr
				}
				if putRes.SHA256 != strings.ToLower(sha) {
					return nil, fmt.Errorf("upstream digest mismatch: expected=%s actual=%s", sha, putRes.SHA256)
				}
				casMisses.Add(1)
				return putRes, nil
			})
			if err != nil {
				http.Error(w, "relay cas pull failed: "+err.Error(), http.StatusBadGateway)
				return
			}
			f, _, oerr := cas.Open(sha)
			if oerr != nil {
				http.Error(w, "relay cas read failed", http.StatusInternalServerError)
				return
			}
			defer func() { _ = f.Close() }()
			w.Header().Set("X-LiveOps-Relay-Cache", "MISS-CACHED")
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = io.Copy(w, f)
			return
		}
		proxy.ServeHTTP(w, r)
	})

	mux.Handle("/", proxy)

	srv := &http.Server{
		Addr:              *listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	logger.Info("liveops-relay listening", "addr", *listen, "zone", *zone, "upstream", upURL.String(), "cacheDir", *cacheDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("liveops-relay exited with error", "err", err)
		os.Exit(1)
	}
}

func defaultCacheDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".liveops", "relay-cas")
}
