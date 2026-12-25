package web

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/yekern/gin-simple-framework/config"
)

const (
	defaultServerHost        = ""
	defaultServerPort        = 8080
	defaultServerAddr        = ":8080"
	defaultReadHeaderTimeout = 10 * time.Second
	defaultReadTimeout       = 30 * time.Second
	defaultIdleTimeout       = 2 * time.Minute
	defaultShutdownTimeout   = 10 * time.Second
)

// ServerConfig configures the HTTP server wrapper.
type ServerConfig struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
	Logger            *slog.Logger
}

// ServerConfigFromEnv reads only the HTTP server fields (host, port, timeouts),
// filling defaults for missing values. HTTP_HOST and HTTP_PORT are joined into
// ServerConfig.Addr with net.JoinHostPort. Invalid ports, invalid durations and
// zero or negative timeouts are recorded in env.Err() and fall back to defaults.
// It does not read APP_DEBUG or HTTP_TRUSTED_PROXIES.
func ServerConfigFromEnv(env *config.Env) ServerConfig {
	host := env.String("HTTP_HOST", defaultServerHost)
	port := env.Int("HTTP_PORT", defaultServerPort)
	if port < 0 || port > 65535 {
		env.AddError("HTTP_PORT", "must be between 0 and 65535")
		port = defaultServerPort
	}
	return ServerConfig{
		Addr:              net.JoinHostPort(host, strconv.Itoa(port)),
		ReadHeaderTimeout: positiveDuration(env, "HTTP_READ_HEADER_TIMEOUT", defaultReadHeaderTimeout),
		ReadTimeout:       positiveDuration(env, "HTTP_READ_TIMEOUT", defaultReadTimeout),
		IdleTimeout:       positiveDuration(env, "HTTP_IDLE_TIMEOUT", defaultIdleTimeout),
		ShutdownTimeout:   positiveDuration(env, "HTTP_SHUTDOWN_TIMEOUT", defaultShutdownTimeout),
	}
}

func positiveDuration(env *config.Env, key string, fallback time.Duration) time.Duration {
	value := env.Duration(key, fallback)
	if value <= 0 {
		env.AddError(key, "must be positive")
		return fallback
	}
	return value
}

// Server wraps *http.Server with graceful shutdown and logging.
type Server struct {
	*http.Server
	cfg    ServerConfig
	logger *slog.Logger
}

// NewServer builds a Server with the given handler and configuration. An empty
// address and a nil logger fall back to their documented defaults. ReadHeaderTimeout,
// ReadTimeout, and IdleTimeout are written to the underlying http.Server as given
// (zero disables that timeout); ShutdownTimeout is stored as given (zero makes
// shutdown force-close immediately). Callers that want defaults use
// ServerConfigFromEnv.
func NewServer(handler http.Handler, cfg ServerConfig) *Server {
	if cfg.Addr == "" {
		cfg.Addr = defaultServerAddr
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		Server: &http.Server{
			Addr:              cfg.Addr,
			Handler:           handler,
			ReadHeaderTimeout: cfg.ReadHeaderTimeout,
			ReadTimeout:       cfg.ReadTimeout,
			IdleTimeout:       cfg.IdleTimeout,
		},
		cfg:    cfg,
		logger: logger.With("component", "http"),
	}
}

type buildableHandler interface {
	Build() error
}

func buildServerHandler(handler http.Handler) error {
	if buildable, ok := handler.(buildableHandler); ok {
		return buildable.Build()
	}
	return nil
}

// Run listens on the configured address, handles SIGINT/SIGTERM, and serves
// until the process signal or ctx cancellation triggers graceful shutdown.
func (s *Server) Run(ctx context.Context) error {
	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		s.logger.Error("http listen failed", "addr", s.cfg.Addr, "error", err.Error())
		return err
	}
	return s.Serve(sigCtx, ln)
}

// Serve serves on ln until ctx is canceled or the server is shut down. Before
// serving it calls Build() on handlers that implement it; a build error is
// returned without serving and the listener is closed.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if ln == nil {
		return errors.New("web: nil listener")
	}
	if err := buildServerHandler(s.Handler); err != nil {
		_ = ln.Close()
		return err
	}

	s.logger.Info("http server listening", "addr", ln.Addr().String())
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- s.Server.Serve(ln)
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		s.logger.Error("http server failed", "error", err.Error())
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
		defer cancel()
		if err := s.Server.Shutdown(shutdownCtx); err != nil {
			s.logger.Error("http server shutdown timed out", "error", err.Error())
			_ = s.Server.Close()
			return err
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.Error("http server failed", "error", err.Error())
			return err
		}
		s.logger.Info("http server stopped")
		return nil
	}
}

// Shutdown forwards directly to the underlying http.Server.Shutdown.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.Server.Shutdown(ctx)
}
