package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
)

// Build & Git metadata — diinjeksi saat build via ldflags -X atau runtime envdad
var (
	BuildNumber   = "928721"
	CommitSHA     = "SHANYAW"
	CommitMessage = "HARUSNYA TERBARU"
)

func init() {
	if val := os.Getenv("BUILD_NUMBER"); val != "" {
		BuildNumber = val
	}
	if val := os.Getenv("COMMIT_SHA"); val != "" {
		CommitSHA = val
	}
	if val := os.Getenv("COMMIT_MESSAGE"); val != "" {
		CommitMessage = val
	}
}

// ─── Healthz ───────────────────────────────────────────────────────────────

type HealthzResponse struct {
	Status        string `json:"status"`
	BuildNumber   string `json:"build_number"`
	CommitSHA     string `json:"commit_sha"`
	CommitMessage string `json:"commit_message"`
}

func Healthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(HealthzResponse{
		Status:        "ok",
		BuildNumber:   BuildNumber,
		CommitSHA:     CommitSHA,
		CommitMessage: CommitMessage,
	})
}

// ─── Hello ─────────────────────────────────────────────────────────────────

func Hello(w http.ResponseWriter, r *http.Request) {
	greeting := fetchGreetingFromDB()
	greeting = fmt.Sprintf("%s 🚀", greeting)

	buildVersion := callExternalVersionAPI(r)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"message": greeting,
		"version": buildVersion,
	})
}

// fetchGreetingFromDB mensimulasikan query DB
func fetchGreetingFromDB() string {
	return "Hello Everyone"
}

// callExternalVersionAPI mensimulasikan panggilan ke external HTTP API
func callExternalVersionAPI(r *http.Request) string {
	version := os.Getenv("APP_VERSION")
	if version == "" {
		version = "dev"
	}
	return version
}

// ─── Version ───────────────────────────────────────────────────────────────

func Version(w http.ResponseWriter, r *http.Request) {
	version := os.Getenv("APP_VERSION")
	if version == "" {
		version = "dev"
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"version": version,
	})
}

// ─── Info ──────────────────────────────────────────────────────────────────

type InfoResponse struct {
	PodName       string `json:"pod_name"`
	Namespace     string `json:"namespace"`
	PodIP         string `json:"pod_ip"`
	NodeName      string `json:"node_name"`
	NodeIP        string `json:"node_ip"`
	BuildNumber   string `json:"build_number"`
	CommitSHA     string `json:"commit_sha"`
	CommitMessage string `json:"commit_message"`
}

// Info menampilkan lokasi pod yang melayani request ini beserta metadata build.
// Lokasinya berasal dari env var yang diisi Downward API di manifest Deployment.
func Info(w http.ResponseWriter, r *http.Request) {
	// Di Kubernetes hostname container secara default sama dengan nama pod.
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(InfoResponse{
		PodName:       envOr("POD_NAME", hostname),
		Namespace:     envOr("POD_NAMESPACE", "unknown"),
		PodIP:         envOr("POD_IP", "unknown"),
		NodeName:      envOr("NODE_NAME", "unknown"),
		NodeIP:        envOr("NODE_IP", "unknown"),
		BuildNumber:   BuildNumber,
		CommitSHA:     CommitSHA,
		CommitMessage: CommitMessage,
	})
}

func envOr(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}
