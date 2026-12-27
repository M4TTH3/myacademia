// Command academia is the myacademia server. It serves the frontend, the
// JSON API and sign-in, and keeps the vault's index and jj history.
//
// Usage:
//
//	ACADEMIA_USERNAME=me ACADEMIA_PASSWORD=... academia -data ./data -frontend ./web/dist
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"myacademia/internal/auth"
	"myacademia/internal/config"
	"myacademia/internal/history"
	"myacademia/internal/index"
	"myacademia/internal/lease"
	"myacademia/internal/pdf"
	"myacademia/internal/schedule"
	"myacademia/internal/server"
	"myacademia/internal/sessions"
	"myacademia/internal/skills"
	"myacademia/internal/store"
	"myacademia/internal/vault"
	"myacademia/internal/workspace"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "academia:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	cfg, err := config.Load(args, os.Getenv, stderr)
	if err != nil {
		return err
	}
	// Child processes (jj) must not inherit or read the password.
	os.Unsetenv(config.EnvPassword)
	hideEnviron()

	log := slog.New(slog.NewJSONHandler(stderr, nil))
	if cfg.PlainHTTP {
		log.Warn("plain-HTTP mode: the session cookie is not Secure; use only for local development")
	}
	if len(cfg.Password.Reveal()) < 12 {
		log.Warn("the password is shorter than 12 characters; use a long passphrase on a public server")
	}

	jjPath, err := history.LookJJ()
	if err != nil {
		return err
	}

	data, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer data.Close()

	maxUpload := cfg.MaxUploadMB << 20
	var pushTo history.MirrorOptions
	if cfg.Repo.URL != "" {
		if pushTo, err = mirrorOptions(cfg, data, maxUpload, log); err != nil {
			return err
		}
		// Starting blank instead would leave a vault that can never push.
		if _, err := history.Restore(ctx, jjPath, data.Vault, data.Temp, pushTo); err != nil {
			if ctx.Err() != nil {
				return errors.New("stopped while restoring the vault, the next start tries again")
			}
			return fmt.Errorf("the vault is empty and could not be restored from %s: %w", config.EnvRepoURL, err)
		}
	}
	leases := lease.New(data.DB, lease.DefaultTTL)
	v, err := vault.Open(vault.Options{Dir: data.Vault, MaxFileSize: maxUpload, Leases: leases, Protected: skills.Protected()})
	if err != nil {
		return err
	}
	defer v.Close()
	repo, err := history.Open(ctx, jjPath, data.Vault, maxUpload)
	if err != nil {
		return err
	}
	// Slides are read with poppler. Without it the server runs, search finds
	// PDFs by name only and the slides tool says why.
	poppler, err := pdf.Look()
	if err != nil {
		log.Warn("the slides tool cannot read PDFs", "err", err.Error())
	}
	idx := index.New(data.DB, v, poppler.Apart(), log)
	hist := history.New(repo, data.DB, v, log)
	if cfg.Repo.URL != "" {
		mirror, err := history.NewMirror(repo, pushTo)
		if err != nil {
			return err
		}
		hist.Push(mirror)
	}
	sched := schedule.NewStore(data.DB, v, idx, log)
	learning := sessions.NewStore(data.DB, v, log)
	hist.NameSessions(learning.OpenFor)
	hist.KeepsItself(sessions.IsMeta)
	workspaces := workspace.NewStore(data.DB, log)
	// Changes update the index and are journalled for the next commit message.
	// The schedule reads the index, so it comes after it.
	v.Observe(idx.Apply)
	v.Observe(hist.Record)
	v.Observe(sched.Apply)
	v.Observe(workspaces.Apply)

	// Catch up with anything changed on disk while the server was down.
	st, err := idx.Reconcile(ctx)
	if err != nil {
		return fmt.Errorf("index the vault: %w", err)
	}
	log.Info("index reconciled", "files", st.Files, "added", st.Added, "updated", st.Updated, "removed", st.Removed)
	if err := sched.Reconcile(ctx); err != nil {
		return fmt.Errorf("read the schedules: %w", err)
	}
	// A vault without a Skills folder gets the starter skills, and every
	// start puts back a missing built-in skill, each in a commit of its own.
	seeded, err := skills.Seed(ctx, v, "server")
	if err != nil {
		return fmt.Errorf("create the starter skills: %w", err)
	}
	builtIn, err := skills.EnsureBuiltIn(ctx, v, "server")
	if err != nil {
		// A vault the server cannot write the skill into still opens.
		log.Error("create the built-in skills", "err", err.Error())
	}
	if seeded || len(builtIn) > 0 {
		title := "Starter skills"
		if !seeded {
			title = "Built-in skills: " + strings.Join(builtIn, ", ")
		}
		id, err := hist.Commit(ctx, title)
		if err != nil {
			return fmt.Errorf("commit the skills: %w", err)
		}
		log.Info("skills created", "folder", skills.Dir, "starter", seeded, "built_in", strings.Join(builtIn, ","), "commit", id)
	}
	// A skill file the user never changed gets its new default.
	updated, err := skills.UpdateDefaults(ctx, v, "server")
	if err != nil {
		log.Error("update the skills", "err", err.Error())
	}
	if len(updated) > 0 {
		id, err := hist.Commit(ctx, "Skills at their new defaults")
		if err != nil {
			return fmt.Errorf("commit the skills: %w", err)
		}
		log.Info("skills updated", "files", strings.Join(updated, ","), "commit", id)
	}

	creds := auth.NewCredentials(cfg.Username, cfg.Password.Reveal())
	srv, err := server.New(server.Options{
		Logger:         log,
		Username:       cfg.Username,
		Credentials:    creds,
		Sessions:       auth.NewSessions(data.DB, auth.DefaultSessionTTL, creds.SessionKey()),
		Keys:           auth.NewKeys(data.DB),
		Limiter:        auth.NewSignInLimiter(),
		FrontendDir:    cfg.FrontendDir,
		Vault:          v,
		Index:          idx,
		History:        hist,
		Leases:         leases,
		Schedule:       sched,
		Learning:       learning,
		Workspaces:     workspaces,
		TempDir:        data.Temp,
		PDF:            poppler,
		PlainHTTP:      cfg.PlainHTTP,
		TrustedProxies: cfg.TrustedProxies,
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	httpSrv := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	// Event streams never go idle, so end them or Shutdown would wait.
	httpSrv.RegisterOnShutdown(srv.EndStreams)
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	log.Info("listening",
		"addr", ln.Addr().String(),
		"data", data.Path,
		"frontend", cfg.FrontendDir,
		"sync_interval", cfg.SyncInterval.String(),
		"max_upload_mb", cfg.MaxUploadMB,
		"plain_http", cfg.PlainHTTP,
		"push_to", cfg.Repo.URL,
	)

	syncCtx, stopSync := context.WithCancel(context.Background())
	syncDone := make(chan struct{})
	pushDone := make(chan struct{})
	textDone := make(chan struct{})
	go func() { idx.Run(syncCtx); close(textDone) }()
	if m := hist.Mirror(); m != nil {
		// The first push checks the whole history.
		m.Kick()
		go func() { m.Run(syncCtx); close(pushDone) }()
	} else {
		close(pushDone)
	}
	go func() {
		defer close(syncDone)
		t := time.NewTicker(cfg.SyncInterval)
		defer t.Stop()
		for {
			select {
			case <-syncCtx.Done():
				return
			case <-t.C:
				syncVault(syncCtx, log, idx, sched, hist, "timer")
			}
		}
	}()

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(ln) }()

	var serveErr error
	select {
	case serveErr = <-errc:
	case <-ctx.Done():
		log.Info("shutting down")
		// Short, so the last commit fits in the 10 seconds Docker gives by default.
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		serveErr = httpSrv.Shutdown(shutdownCtx)
		cancel()
	}
	stopSync()
	<-syncDone
	<-pushDone
	<-textDone
	// Commit what changed since the last tick. The signal context is done,
	// so this gets its own.
	finalCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	syncVault(finalCtx, log, idx, sched, hist, "shutdown")
	if serveErr != nil {
		return serveErr
	}
	log.Info("stopped")
	return nil
}

// syncVault reconciles the index and schedules with the files and commits the vault to jj.
func syncVault(ctx context.Context, log *slog.Logger, idx *index.Index, sched *schedule.Store, hist *history.History, why string) {
	if st, err := idx.Reconcile(ctx); err != nil {
		log.Error("index reconcile failed", "err", err.Error())
	} else if st.Added+st.Updated+st.Removed > 0 {
		log.Info("index reconciled", "files", st.Files, "added", st.Added, "updated", st.Updated, "removed", st.Removed)
	}
	if err := sched.Reconcile(ctx); err != nil {
		log.Error("schedule reconcile failed", "err", err.Error())
	}
	id, err := hist.Commit(ctx, "")
	// A push that failed is tried again on each tick.
	if m := hist.Mirror(); m != nil {
		m.Kick()
	}
	if err != nil {
		log.Error("commit failed", "reason", why, "err", err.Error())
		return
	}
	if id != "" {
		log.Info("committed", "reason", why, "commit", id)
	}
}

// mirrorOptions say how to reach the configured repository.
func mirrorOptions(cfg config.Config, data *store.DataDir, limit int64, log *slog.Logger) (history.MirrorOptions, error) {
	known := cfg.Repo.KnownHosts
	if known == "" {
		known = filepath.Join(data.State, "known_hosts")
		if err := os.WriteFile(known, []byte(history.GitHubHostKeys), 0o600); err != nil {
			return history.MirrorOptions{}, err
		}
	}
	var public func(context.Context) (bool, error)
	if cfg.Repo.GitHub != "" {
		public = history.GitHubPublic(cfg.Repo.GitHub)
	}
	return history.MirrorOptions{
		URL:        cfg.Repo.URL,
		Key:        cfg.Repo.Key,
		KnownHosts: known,
		Limit:      limit,
		Public:     public,
		Logger:     log,
	}, nil
}
