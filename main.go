package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/course/backend-go/internal/handler"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	// ── 1. Port ─────────────────────────────────────────────────────────────
	port := os.Getenv("APP_PORT")
	if port == "" {
		port = "4000"
	}

	// ── 2. Router ───────────────────────────────────────────────────────────
	r := chi.NewRouter()
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.RequestID)

	// ── 3. Routes ───────────────────────────────────────────────────────────
	r.Get("/healthz", handler.Healthz)
	r.Get("/api/v1/hello", handler.Hello)
	r.Get("/api/v1/version", handler.Version)
	r.Get("/api/v1/info", handler.Info)
	registerLogRoute(r)

	// ── 4. HTTP Server ──────────────────────────────────────────────────────
	srv := &http.Server{
		Addr:    ":" + port,
		Handler: r,
	}

	go func() {
		log.Printf("Server running on port %s\n", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server error: %v\n", err)
		}
	}()

	// ── 5. Graceful shutdown ─────────────────────────────────────────────────
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	<-quit

	fmt.Println("\nShutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}
	fmt.Println("Server stopped.")
}

// registerLogRoute mendaftarkan GET /log jika LOG_BUCKET diisi. Kegagalan di
// sini hanya mematikan fitur log, bukan aplikasinya.
func registerLogRoute(r chi.Router) {
	bucket := os.Getenv("LOG_BUCKET")
	if bucket == "" {
		log.Println("LOG_BUCKET is empty, /log endpoint disabled")
		return
	}

	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		log.Printf("AWS config error, /log endpoint disabled: %v\n", err)
		return
	}
	r.Method(http.MethodGet, "/log", handler.NewLogHandler(s3.NewFromConfig(cfg), bucket, os.Getenv("LOG_PREFIX")))
}
