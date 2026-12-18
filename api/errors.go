package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	ldapclient "github.com/halladj/ldap-admin-tool/internal/ldap"
	"github.com/halladj/ldap-admin-tool/internal/validate"
)

// errUnavailable marks failures to connect or bind to the LDAP server.
var errUnavailable = errors.New("LDAP server unavailable")

type unavailableError struct{ err error }

func (e unavailableError) Error() string { return e.err.Error() }
func (e unavailableError) Unwrap() []error {
	return []error{errUnavailable, e.err}
}

// fail logs the full error server-side and returns a sanitized response:
// 404 / 409 for known conditions, 503 when LDAP is unreachable, 500 otherwise.
// Internal details (LDAP result codes, DNs, bind errors) never reach the client.
func (s *Server) fail(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ldapclient.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ldapclient.ErrAlreadyExists):
		status = http.StatusConflict
	case errors.Is(err, ldapclient.ErrRejected):
		status = http.StatusBadRequest
	case errors.Is(err, errUnavailable), errors.Is(err, ldapclient.ErrUnavailable):
		status = http.StatusServiceUnavailable
	}
	s.log.Error("request failed",
		"status", status,
		"path", c.Request.URL.Path,
		"err", err,
		"request_id", c.GetString("request_id"),
	)
	c.AbortWithStatusJSON(status, ErrorResponse{Error: publicMessage(err)})
}

// publicMessage returns a client-safe description of err.
func publicMessage(err error) string {
	switch {
	case errors.Is(err, ldapclient.ErrNotFound), errors.Is(err, ldapclient.ErrAlreadyExists):
		// These messages are built from identifiers only (e.g. "user 'jdoe': not found").
		return err.Error()
	case errors.Is(err, ldapclient.ErrRejected):
		return "rejected by the LDAP server (invalid value or password policy)"
	case errors.Is(err, errUnavailable), errors.Is(err, ldapclient.ErrUnavailable):
		return "LDAP server unavailable"
	default:
		return "internal error"
	}
}

func (s *Server) badRequest(c *gin.Context, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, ErrorResponse{Error: "request body too large"})
		return
	}
	c.AbortWithStatusJSON(http.StatusBadRequest, ErrorResponse{Error: err.Error()})
}

// validatePathParams rejects malformed :uid / :name path parameters before any handler runs.
func validatePathParams() gin.HandlerFunc {
	return func(c *gin.Context) {
		if uid, ok := c.Params.Get("uid"); ok {
			if err := validate.Ref("uid", uid); err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, ErrorResponse{Error: err.Error()})
				return
			}
		}
		if name, ok := c.Params.Get("name"); ok {
			if err := validate.Ref("group name", name); err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, ErrorResponse{Error: err.Error()})
				return
			}
		}
		c.Next()
	}
}

// validateGroups checks references to existing groups (lenient, see validate.Ref).
func validateGroups(groups []string) error {
	for _, g := range groups {
		if err := validate.Ref("group name", g); err != nil {
			return err
		}
	}
	return nil
}

// validateUIDs checks references to existing users (lenient, see validate.Ref).
func validateUIDs(uids []string) error {
	for _, u := range uids {
		if err := validate.Ref("uid", u); err != nil {
			return err
		}
	}
	return nil
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
