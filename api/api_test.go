package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/halladj/ldap-admin-tool/internal/config"
	ldapclient "github.com/halladj/ldap-admin-tool/internal/ldap"
)

const testKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// newTestRouter builds the same route table as Start, without listening.
// Requests in these tests are rejected before any LDAP connection is attempted.
func newTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	// "ldaps://invalid.invalid" fails DNS resolution immediately if a test ever
	// reaches LDAP by mistake (instead of a long dial timeout).
	s := NewServer(&config.Config{APIKey: testKey, LDAPServer: "ldaps://invalid.invalid"}, "x")
	return s.routes()
}

func do(r http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("X-Api-Key", key)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestAPIKeyRequired(t *testing.T) {
	r := newTestRouter(t)
	for _, key := range []string{"", "wrong", testKey[:63]} {
		if w := do(r, "GET", "/api/v1/users", key, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("key %q: got %d, want 401", key, w.Code)
		}
	}
}

func TestSwaggerDisabledByDefault(t *testing.T) {
	r := newTestRouter(t)
	if w := do(r, "GET", "/swagger/index.html", "", ""); w.Code != http.StatusNotFound {
		t.Errorf("got %d, want 404", w.Code)
	}
}

func TestPathParamValidation(t *testing.T) {
	r := newTestRouter(t)
	// References to existing entries are validated leniently (DNs/filters are
	// escaped), so only values that can never be valid are rejected up front.
	long := strings.Repeat("a", 257)
	cases := []struct{ method, path string }{
		{"GET", "/api/v1/users/a%0Ab"},
		{"DELETE", "/api/v1/users/" + long},
		{"GET", "/api/v1/groups/x%00y"},
		{"DELETE", "/api/v1/groups/" + long},
	}
	for _, tc := range cases {
		if w := do(r, tc.method, tc.path, testKey, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: got %d, want 400", tc.method, tc.path, w.Code)
		}
	}
}

func TestCreateUserValidation(t *testing.T) {
	r := newTestRouter(t)
	bodies := []string{
		`{"first_name":"John","last_name":"Doe","email":"jdoe@example.com\r\nBcc: x@y.z"}`,
		`{"first_name":"John","last_name":"Doe","email":"jdoe@example.com","uid":"j,doe"}`,
		`{"first_name":"John","last_name":"Doe","email":"jdoe@example.com","groups":["a\nb"]}`,
		`{"first_name":"John","last_name":"Doe","email":"jdoe@example.com","uid":"Admin"}`,
		`{"first_name":"John","last_name":"Doe","email":"jdoe@example.com","password":"short"}`,
		`{"first_name":"","last_name":"Doe","email":"jdoe@example.com"}`,
	}
	for _, b := range bodies {
		if w := do(r, "POST", "/api/v1/users", testKey, b); w.Code != http.StatusBadRequest {
			t.Errorf("body %s: got %d, want 400 (%s)", b, w.Code, w.Body.String())
		}
	}
}

func TestBodySizeLimit(t *testing.T) {
	r := newTestRouter(t)
	big := `{"first_name":"` + strings.Repeat("a", 2<<20) + `","last_name":"x","email":"a@b.cd"}`
	if w := do(r, "POST", "/api/v1/users", testKey, big); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("got %d, want 413", w.Code)
	}
}

func TestPublicMessageHidesInternals(t *testing.T) {
	internal := errors.New("LDAP Result Code 49 \"Invalid Credentials\": bind cn=admin,dc=x")
	if got := publicMessage(internal); got != "internal error" {
		t.Errorf("got %q", got)
	}
	if got := publicMessage(unavailableError{internal}); got != "LDAP server unavailable" {
		t.Errorf("got %q", got)
	}
	nf := fmt.Errorf("user 'jdoe': %w", ldapclient.ErrNotFound)
	if got := publicMessage(nf); got != "user 'jdoe': not found" {
		t.Errorf("got %q", got)
	}
}
