// Package httpapi implements the read-only `sc-search serve` gateway.
package httpapi

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/db"
	scversion "github.com/frankxiong/sc-search/internal/version"
)

const (
	defaultReadTimeout    = 5 * time.Second
	defaultWriteTimeout   = 5 * time.Second
	defaultShutdownPeriod = 5 * time.Second
	maxRequestBodyBytes   = 64 << 10
)

// Config is the startup contract for `sc-search serve`.
type Config struct {
	Addr    string
	Token   string
	DBPath  string
	Version string
	// ReadTimeout/WriteTimeout are intentionally 5s by default; tests may
	// shorten them. A zero value keeps the safe default.
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
}

// Server owns the read-only DB handle, HTTP mux and per-session focus map.
type Server struct {
	cfg        Config
	db         *sql.DB
	sessions   *SessionFocusMap
	httpServer *http.Server
}

// New validates the security boundary and opens the knowledge DB read-only.
// Binding a non-loopback address without SC_SEARCH_HTTP_TOKEN is refused here,
// before any listener exists.
func New(cfg Config) (*Server, error) {
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = "127.0.0.1:8787"
	}
	cfg.Token = strings.TrimSpace(cfg.Token)
	if err := validateAddr(cfg.Addr, cfg.Token); err != nil {
		return nil, err
	}
	if cfg.Version == "" {
		cfg.Version = scversion.Version
	}
	if cfg.ReadTimeout <= 0 {
		cfg.ReadTimeout = defaultReadTimeout
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = defaultWriteTimeout
	}
	conn, err := db.OpenReadOnly(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, db: conn, sessions: NewSessionFocusMap(512, 15*time.Minute)}
	s.httpServer = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: cfg.ReadTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       60 * time.Second,
	}
	return s, nil
}

// Close releases the read-only DB handle.
func (s *Server) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Handler exposes the middleware-wrapped mux for httptest and embedding.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/ask", s.handleAsk)
	mux.HandleFunc("GET /v1/meta", s.handleMeta)
	mux.HandleFunc("GET /v1/health", s.handleHealth)
	return s.withRecovery(s.withAuth(s.withTimeout(mux)))
}

// Run listens until ctx is cancelled, then shuts down gracefully.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), defaultShutdownPeriod)
			defer cancel()
			_ = s.httpServer.Shutdown(shutdownCtx)
		case <-done:
		}
	}()
	err = s.httpServer.Serve(ln)
	close(done)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func validateAddr(addr, token string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid --addr %q: %w", addr, err)
	}
	if strings.TrimSpace(port) == "" {
		return fmt.Errorf("--addr must include a port")
	}
	if strings.TrimSpace(token) != "" || isLoopbackHost(host) {
		return nil
	}
	return fmt.Errorf("refusing to bind non-loopback %q without SC_SEARCH_HTTP_TOKEN", addr)
}

func isLoopbackHost(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if h == "" {
		return false
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Token != "" && !s.hasValidToken(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="sc-search"`)
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hasValidToken(r *http.Request) bool {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	got := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.Token)) == 1
}

func (s *Server) withTimeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), s.cfg.ReadTimeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		defer func() {
			if rec := recover(); rec != nil {
				writeError(w, http.StatusInternalServerError, "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
