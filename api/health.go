package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type healthResponse struct {
	Status string `json:"status"`
	LDAP   string `json:"ldap"`
	Time   string `json:"time"`
}

// healthCache remembers the last LDAP connectivity check so /health, which is
// unauthenticated, cannot be used to hammer slapd with admin binds.
type healthCache struct {
	mu      sync.Mutex
	checked time.Time
	ok      bool
}

const healthTTL = 10 * time.Second

func (s *Server) healthCheck(c *gin.Context) {
	s.health.mu.Lock()
	if time.Since(s.health.checked) > healthTTL {
		client, err := s.newClient()
		s.health.ok = err == nil
		if err == nil {
			client.Close()
		}
		s.health.checked = time.Now()
	}
	ok := s.health.ok
	s.health.mu.Unlock()

	resp := healthResponse{Time: time.Now().UTC().Format(time.RFC3339), Status: "ok", LDAP: "ok"}
	if !ok {
		resp.Status, resp.LDAP = "degraded", "unreachable"
		c.JSON(http.StatusServiceUnavailable, resp)
		return
	}
	c.JSON(http.StatusOK, resp)
}
