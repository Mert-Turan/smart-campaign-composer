package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadiness(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pingErr error
		status  int
		body    string
	}{
		{"database up", nil, http.StatusOK, `"status":"ready"`},
		{"database down", errors.New("secret-host refused"), http.StatusServiceUnavailable, `"status":"not_ready"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Readiness(func(context.Context) error { return tc.pingErr })(rec, httptest.NewRequest("GET", "/readyz", nil))
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.body) {
				t.Errorf("got %d %s", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "secret-host") {
				t.Error("response leaks the underlying error")
			}
		})
	}
}
