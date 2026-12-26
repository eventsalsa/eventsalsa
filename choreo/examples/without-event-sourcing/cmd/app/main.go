// Command app runs the state-based invoicing HTTP server.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"eventsalsa.dev/choreo/examples/without-event-sourcing/bootstrap"
	apphttp "eventsalsa.dev/choreo/examples/without-event-sourcing/internal/delivery/http"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	paymentURL := envOrDefault("PAYMENT_GATEWAY_URL", "http://127.0.0.1:9001")
	emailURL := envOrDefault("EMAIL_NOTIFIER_URL", "http://127.0.0.1:9002")
	addr := envOrDefault("ADDR", ":8080")

	app, err := bootstrap.Open(ctx, bootstrap.DatabaseURL(), paymentURL, emailURL)
	if err != nil {
		return err
	}
	defer app.Close()

	authSecret, err := randomSecret()
	if err != nil {
		return err
	}
	webhookSecret, err := randomSecret()
	if err != nil {
		return err
	}
	auth, err := apphttp.NewTokenAuthority(authSecret)
	if err != nil {
		return err
	}
	webhookVerifier, err := apphttp.NewWebhookVerifier(webhookSecret)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           apphttp.NewHandler(app.Commands, app.Queries, auth, webhookVerifier),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if shutErr := srv.Shutdown(shutdownCtx); shutErr != nil {
			log.Printf("shutdown server: %v", shutErr)
		}
	}()

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func randomSecret() ([]byte, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return b, err
}
