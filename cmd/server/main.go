package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/StephenCotterrell/azulwithfriends/internal/database"
	"github.com/StephenCotterrell/azulwithfriends/internal/httpapp"
	"github.com/StephenCotterrell/azulwithfriends/internal/turnpush"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("server command failed", "error", err)
		os.Exit(1)
	}
}

// Keep the development preview switch independent of a production invitation.
func privateCoachEnabled(publishableKey string) bool {
	if strings.HasPrefix(publishableKey, "pk_live_") {
		return os.Getenv("AZUL_PRIVATE_COACH_ENABLED") == "true"
	}
	return os.Getenv("AZUL_LABS_ENABLED") == "true"
}

func run(ctx context.Context, args []string) error {
	migrate := len(args) == 1 && args[0] == "migrate"
	smoke := len(args) == 1 && args[0] == "coach-smoke"
	if len(args) > 0 && !migrate && !smoke {
		return errors.New("usage: server [migrate|coach-smoke]")
	}
	dbEnv := "DATABASE_URL"
	if migrate {
		dbEnv = "DATABASE_URL_UNPOOLED"
	}
	url := os.Getenv(dbEnv)
	if url == "" {
		return fmt.Errorf("%s is required", dbEnv)
	}
	if smoke && (!localSmokeDatabase(url) || os.Getenv("PGSERVICE") != "" || os.Getenv("PGSERVICEFILE") != "") {
		return errors.New("coach-smoke requires an explicit local disposable PostgreSQL endpoint without service configuration")
	}
	pool, err := database.Open(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if migrate {
		if err := database.Migrate(startup, pool); err != nil {
			return fmt.Errorf("migrate database: %w", err)
		}
		slog.Info("database migrations complete")
		return nil
	}
	if err := database.CheckSchema(startup, pool); err != nil {
		return fmt.Errorf("verify database schema (run server migrate before starting): %w", err)
	}
	cancel()

	dist := os.Getenv("WEB_DIST_DIR")
	if dist == "" {
		dist = "web/dist"
	}
	index, err := os.Stat(filepath.Join(dist, "index.html"))
	if err != nil || !index.Mode().IsRegular() {
		return fmt.Errorf("frontend build missing: expected %s/index.html", dist)
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	publishableKey := os.Getenv("CLERK_PUBLISHABLE_KEY")
	clerk, err := httpapp.NewClerkAuth(httpapp.ClerkAuthConfig{
		Enabled:        os.Getenv("AZUL_MY_GAMES_ACCOUNTS_ENABLED") == "true",
		PublishableKey: publishableKey,
		Issuer:         os.Getenv("CLERK_ISSUER"),
		Origin:         os.Getenv("AZUL_MY_GAMES_ORIGIN"),
		JWTKey:         os.Getenv("CLERK_JWT_KEY"),
	})
	if err != nil {
		slog.Warn("My Games accounts disabled", "reason", err)
	}
	secureCookies := os.Getenv("ALLOW_INSECURE_COOKIES") != "true"
	labs, err := httpapp.NewLabs(httpapp.LabsConfig{
		Enabled:              privateCoachEnabled(publishableKey),
		PublishableKey:       publishableKey,
		Issuer:               os.Getenv("CLERK_ISSUER"),
		Origin:               os.Getenv("AZUL_LABS_ORIGIN"),
		JWTKey:               os.Getenv("CLERK_JWT_KEY"),
		AllowedUserIDs:       os.Getenv("AZUL_LABS_USER_IDS"),
		AllowInsecureCookies: !secureCookies,
	})
	if err != nil {
		slog.Warn("private Labs disabled", "reason", err)
	}
	bindHost := ""
	if smoke {
		if labs == nil || !strings.HasPrefix(publishableKey, "pk_test_") || !validSmokeOrigin(os.Getenv("AZUL_LABS_ORIGIN"), port) {
			return errors.New("coach-smoke requires development Labs on this server's exact HTTP loopback origin")
		}
		bindHost = "127.0.0.1"
	}
	var push *turnpush.Service
	if !smoke && os.Getenv("WEB_PUSH_ENABLED") == "true" {
		push, err = turnpush.New(pool, os.Getenv("WEB_PUSH_VAPID_PRIVATE_KEY"), os.Getenv("WEB_PUSH_CONTACT"))
		if err != nil {
			slog.Warn("turn alerts disabled", "reason", err)
		} else {
			workerCtx, stopWorker := context.WithCancel(ctx)
			workerDone := make(chan struct{})
			go func() { defer close(workerDone); push.Run(workerCtx) }()
			defer func() { stopWorker(); <-workerDone }()
		}
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(bindHost, port))
	if err != nil {
		return err
	}
	defer listener.Close()
	if smoke {
		if err := armCoachSmoke(ctx, labs); err != nil {
			return err
		}
	}
	clockChanges := make(chan struct{}, 1)
	// Keep processing committed clock changes until in-flight handlers drain.
	clockCtx, stopClock := context.WithCancel(context.WithoutCancel(ctx))
	clockDone := make(chan struct{})
	go func() {
		defer close(clockDone)
		database.RunClockWorker(clockCtx, pool, clockChanges)
	}()
	defer func() { stopClock(); <-clockDone }()
	practiceEnabled := os.Getenv("AZUL_ACCOUNT_PRACTICE_ENABLED") == "true"
	var questions *httpapp.PracticeQuestions
	if !smoke {
		questions, err = configuredPracticeQuestions(practiceEnabled && clerk != nil, os.Getenv)
		if err != nil {
			slog.Warn("paid practice questions disabled", "reason", err)
		}
	}
	server := &http.Server{
		Handler:           httpapp.WithPracticeQuestions(pool, dist, secureCookies, push, clockChanges, clerk, labs, practiceEnabled, questions),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 * 1024,
	}
	slog.Info("serving frontend and API", "port", port)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(drain)
	}
}
