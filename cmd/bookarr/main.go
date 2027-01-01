// Command bookarr runs the Bookarr server.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/notnedm/bookarr/internal/acquisition"
	"github.com/notnedm/bookarr/internal/api"
	"github.com/notnedm/bookarr/internal/auth"
	"github.com/notnedm/bookarr/internal/config"
	"github.com/notnedm/bookarr/internal/db"
	"github.com/notnedm/bookarr/internal/events"
	"github.com/notnedm/bookarr/internal/imagecache"
	"github.com/notnedm/bookarr/internal/irc"
	"github.com/notnedm/bookarr/internal/jobs"
	"github.com/notnedm/bookarr/internal/library"
	"github.com/notnedm/bookarr/internal/metadata"
	"github.com/notnedm/bookarr/internal/notify"
	"github.com/notnedm/bookarr/internal/plex"
	"github.com/notnedm/bookarr/internal/provision"
	"github.com/notnedm/bookarr/internal/prowlarrsync"
	"github.com/notnedm/bookarr/internal/store"
)

// version and commit are set with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = ""
)

const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bookarr:", err)
		os.Exit(1)
	}
}

func run() error {
	startedAt := time.Now().UTC()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := newLogger(cfg)
	slog.SetDefault(logger)
	for _, warning := range cfg.Warnings {
		logger.Warn(warning)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, err := db.Open(filepath.Join(cfg.DataDir, "bookarr.db"))
	if err != nil {
		return err
	}
	defer conn.Close()
	st := store.New(conn)
	// Before anything reads a setting.
	if err := st.SetEnv(cfg.Env.Settings); err != nil {
		return err
	}
	st.SetEnvAPIKey(cfg.APIKey)
	if err := bootstrap(ctx, st); err != nil {
		return fmt.Errorf("first-boot setup: %w", err)
	}
	if err := provision.Apply(ctx, st, cfg.Env, logger); err != nil {
		return fmt.Errorf("provisioning: %w", err)
	}
	if err := st.MergeDuplicateSeries(ctx); err != nil {
		return fmt.Errorf("merging duplicate series: %w", err)
	}

	hc := &http.Client{
		Timeout:   30 * time.Second,
		Transport: userAgent{agent: "Bookarr/" + version, next: http.DefaultTransport},
	}

	metaSettings, err := st.Metadata(ctx)
	if err != nil {
		return err
	}
	meta := metadata.New(metadata.Config(metaSettings), hc, logger)
	meta.SetStore(store.MetadataCache{St: st})
	images := imagecache.New(st, hc, imagecache.Options{
		Dir:        filepath.Join(cfg.DataDir, "cache", "images"),
		MaxBytes:   int64(cfg.Cache.ImageMaxMB) << 20,
		ExtraHosts: cfg.Cache.ImageHosts,
		Origins:    meta.EndpointOverrides,
	}, logger)
	hub := events.New()
	plexSettings, err := st.Plex(ctx)
	if err != nil {
		return err
	}
	plexClient := &plex.Client{ClientID: plexSettings.ClientID, Product: "Bookarr", Version: version, HTTP: hc}
	lib := library.New(st, meta, logger)
	lib.ConverterDataDir = cfg.DataDir
	lib.DataDir = cfg.DataDir
	lib.ConversionConcurrency = cfg.Conversion.Concurrency
	// What an interrupted upload left behind.
	if err := library.CleanStaging(cfg.Upload.TempDir); err != nil {
		logger.Warn("cleaning upload staging folders", "error", err)
	}
	acq := acquisition.New(st, lib, hc, logger)
	acq.Events = hub
	ircManager := irc.NewManager(logger, version)
	// Runs once the server and scheduler have stopped, before the database closes.
	defer ircManager.Close()
	acq.IRC = ircManager
	notifier := notify.New(st, hc, logger)
	lib.Sender, acq.Sender = notifier, notifier
	notifier.Start()
	// Stopped once everything that sends has, before the database closes.
	defer notifier.Stop(5 * time.Second)

	prowlarr := prowlarrsync.New(st, hc, logger)

	scheduler, err := newScheduler(ctx, st, lib, acq, prowlarr, images, logger)
	if err != nil {
		return err
	}

	apiServer := api.New(api.Deps{
		Store: st, Config: cfg, Logger: logger, HTTPClient: hc, Jobs: scheduler,
		Metadata: meta, Plex: plexClient, Library: lib, Acquisition: acq, Prowlarr: prowlarr,
		IRC: ircManager, Events: hub, Images: images, Notify: notifier, Version: version,
		Commit: commit[:min(len(commit), 7)], StartedAt: startedAt,
	})
	server := &http.Server{
		Addr:    listenAddr(cfg),
		Handler: apiServer.Handler(),
		// No write timeout: file downloads may take arbitrarily long.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	// Open event streams would otherwise hold Shutdown until its timeout.
	server.RegisterOnShutdown(apiServer.CloseStreams)
	// After Handler(), which sets lib.Events and lib.Notify.
	lib.StartConversions(ctx)
	lib.RefreshUnmapped() // the Activity badge needs a count before the first scan

	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}

	jobsDone := make(chan struct{})
	go func() {
		defer close(jobsDone)
		scheduler.Start(ctx)
	}()

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	logger.Info("bookarr started", "version", version, "address", listener.Addr().String(), "urlBase", cfg.URLBase, "dataDir", cfg.DataDir)

	select {
	case err = <-serveErr:
	case <-ctx.Done():
		logger.Info("shutting down")
	}
	stop() // a second signal now kills the process

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if serr := server.Shutdown(shutdownCtx); serr != nil {
		logger.Warn("closing remaining connections", "error", serr)
		server.Close()
	}
	apiServer.Close(10 * time.Second) // before the deferred database close
	lib.WaitConversions()
	select {
	case <-jobsDone:
	case <-shutdownCtx.Done():
		logger.Warn("jobs still running at shutdown")
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func newLogger(cfg config.Config) *slog.Logger {
	var level slog.Level
	_ = level.UnmarshalText([]byte(cfg.LogLevel)) // validated by config.Load
	opts := &slog.HandlerOptions{Level: level}
	if cfg.LogFormat == "json" {
		return slog.New(slog.NewJSONHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

// listenAddr is the TCP address to serve on; BindAddr "*" means every
// interface.
func listenAddr(cfg config.Config) string {
	host := strings.Trim(cfg.BindAddr, "[]")
	if host == "*" {
		host = ""
	}
	return net.JoinHostPort(host, strconv.Itoa(cfg.Port))
}

// bootstrap generates the API key and Plex client id on first boot.
func bootstrap(ctx context.Context, st *store.Store) error {
	key, err := st.APIKey(ctx)
	if err != nil {
		return err
	}
	if key == "" {
		var b [16]byte
		rand.Read(b[:]) // never fails
		if err := st.SetAPIKey(ctx, fmt.Sprintf("%x", b)); err != nil {
			return err
		}
	}
	plex, err := st.Plex(ctx)
	if err != nil {
		return err
	}
	if plex.ClientID == "" {
		plex.ClientID = newUUID()
		return st.SetPlex(ctx, plex)
	}
	return nil
}

// newUUID returns a random (version 4) UUID.
func newUUID() string {
	var b [16]byte
	rand.Read(b[:]) // never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// newScheduler registers the background jobs and ties their last-run state to
// the job_runs table.
func newScheduler(ctx context.Context, st *store.Store, lib *library.Service, acq *acquisition.Service,
	prowlarr *prowlarrsync.Service, images *imagecache.Cache, logger *slog.Logger) (*jobs.Scheduler, error) {
	settings, err := st.Acquisition(ctx)
	if err != nil {
		return nil, err
	}
	prowlarrSettings, err := st.Prowlarr(ctx)
	if err != nil {
		return nil, err
	}
	s := jobs.New(logger)
	runs, err := st.ListJobRuns(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		s.Restore(jobs.Status{Name: r.Name, LastRun: &r.LastRun, LastDurationMs: r.LastDurationMs, LastError: r.LastError})
	}
	s.Persist = func(status jobs.Status) {
		// Not ctx: a run that finishes during shutdown is still recorded.
		err := st.SaveJobRun(context.Background(), store.JobRun{
			Name: status.Name, LastRun: *status.LastRun,
			LastDurationMs: status.LastDurationMs, LastError: status.LastError,
		})
		if err != nil {
			logger.Warn("saving job run", "job", status.Name, "error", err)
		}
	}
	// interval falls back to def for unset or nonsensical settings.
	interval := func(n int, unit, def time.Duration) time.Duration {
		if n <= 0 {
			return def
		}
		return time.Duration(n) * unit
	}
	s.Register("queue", "Download queue monitor",
		interval(settings.QueuePollSeconds, time.Second, 30*time.Second), acq.PollQueue)
	s.Register("missing", "Search missing books",
		interval(settings.MissingSearchHours, time.Hour, 12*time.Hour), acq.SearchMissing)
	s.Register("prowlarr", "Prowlarr indexer sync",
		interval(prowlarrSettings.SyncIntervalMinutes, time.Minute, time.Hour), prowlarr.Job)
	s.Register("cache", "Cache cleanup", 24*time.Hour, func(ctx context.Context) error {
		return errors.Join(images.Evict(ctx), st.PurgeMetadataCache(ctx),
			st.PurgeNotifications(ctx, time.Now().Add(-90*24*time.Hour)))
	})
	s.Register("refresh", "Refresh metadata", 24*time.Hour, func(ctx context.Context) error {
		ids, err := st.StaleBookIDs(ctx, time.Now().Add(-7*24*time.Hour), 200)
		if err != nil {
			return err
		}
		var first error
		failed := 0
		for i, id := range ids {
			if i > 0 {
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := lib.RefreshBook(ctx, id); err != nil {
				logger.Warn("refreshing metadata", "book", id, "error", err)
				if failed++; first == nil {
					first = err
				}
			}
		}
		if failed > 0 {
			return fmt.Errorf("%d of %d books failed to refresh: %w", failed, len(ids), first)
		}
		return nil
	})
	s.Register("scan", "Library scan", 6*time.Hour, lib.ScanAll)
	s.Register("sessions", "Expired session cleanup", time.Hour, func(ctx context.Context) error {
		return auth.PurgeExpired(ctx, st)
	})
	return s, nil
}

// userAgent sets the User-Agent on requests that do not carry one.
type userAgent struct {
	agent string
	next  http.RoundTripper
}

func (t userAgent) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Header.Get("User-Agent") == "" {
		r = r.Clone(r.Context())
		r.Header.Set("User-Agent", t.agent)
	}
	return t.next.RoundTrip(r)
}
