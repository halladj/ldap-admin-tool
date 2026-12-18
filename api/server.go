package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	swaggerfiles "github.com/swaggo/files"
	ginswagger "github.com/swaggo/gin-swagger"

	_ "github.com/halladj/ldap-admin-tool/docs"
	"github.com/halladj/ldap-admin-tool/internal/config"
	ldapclient "github.com/halladj/ldap-admin-tool/internal/ldap"
)

// Server holds the config and admin credentials used for per-request LDAP connections.
type Server struct {
	cfg       *config.Config
	adminPass string
	log       *slog.Logger
	health    healthCache
}

// NewServer creates a new API server instance.
func NewServer(cfg *config.Config, adminPass string) *Server {
	return &Server{
		cfg:       cfg,
		adminPass: adminPass,
		log:       slog.New(slog.NewJSONHandler(os.Stdout, nil)),
	}
}

// Start registers all routes and begins listening on addr (host:port).
// Blocks until SIGTERM or SIGINT, then drains in-flight requests for up to 10 seconds.
func (s *Server) Start(addr string) error {
	gin.SetMode(gin.ReleaseMode)
	r := s.routes()

	srv := &http.Server{
		Addr:         addr,
		Handler:      r,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	s.log.Info("API server starting", "addr", addr, "swagger", s.cfg.EnableSwagger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			serveErr <- err
			stop()
		}
	}()

	<-ctx.Done()
	select {
	case err := <-serveErr:
		// e.g. port already in use: exit non-zero so systemd restarts / reports it.
		return fmt.Errorf("server error: %w", err)
	default:
	}
	s.log.Info("shutting down gracefully...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func (s *Server) newClient() (*ldapclient.Client, error) {
	client, err := ldapclient.NewClient(s.cfg, s.adminPass)
	if err != nil {
		return nil, unavailableError{err}
	}
	return client, nil
}

// routes builds the HTTP handler with all middleware and endpoints.
func (s *Server) routes() *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(requestID())
	r.Use(securityHeaders())
	r.Use(structuredLogger(s.log))

	r.Use(maxBodySize(1 << 20)) // 1 MiB is plenty for any request this API accepts

	// Public endpoints (no API key required)
	r.GET("/health", s.healthCheck)
	if s.cfg.EnableSwagger {
		r.GET("/swagger/*any", ginswagger.WrapHandler(swaggerfiles.Handler))
	}

	v1 := r.Group("/api/v1")
	v1.Use(apiKeyAuth(s.cfg.APIKey))
	v1.Use(rateLimiter()) // after auth, so unauthenticated traffic cannot exhaust the budget
	v1.Use(validatePathParams())

	v1.GET("/users", s.listUsers)
	v1.POST("/users", s.createUser)
	v1.GET("/users/:uid", s.getUser)
	v1.DELETE("/users/:uid", s.deleteUser)
	v1.PUT("/users/:uid/password", s.changePassword)
	v1.PUT("/users/:uid/email", s.changeEmail)
	v1.POST("/users/:uid/groups", s.addUserToGroups)
	v1.DELETE("/users/:uid/groups", s.removeUserFromGroups)

	v1.GET("/groups", s.listGroups)
	v1.POST("/groups", s.createGroup)
	v1.GET("/groups/:name", s.getGroup)
	v1.DELETE("/groups/:name", s.deleteGroup)
	v1.POST("/groups/:name/members", s.addGroupMembers)
	v1.DELETE("/groups/:name/members", s.removeGroupMembers)

	return r
}
