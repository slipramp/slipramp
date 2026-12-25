package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/slipramp/slipramp/internal/health"
	"github.com/slipramp/slipramp/internal/productidentity"
)

type recordingHealthService struct {
	requests []health.Subject
	err      error
}

func (s *recordingHealthService) Summary(_ context.Context, subject health.Subject) (health.Summary, error) {
	s.requests = append(s.requests, subject)
	return health.Summary{State: "unconfigured", Metrics: []health.Metric{}}, s.err
}

func (s *recordingHealthService) History(_ context.Context, subject health.Subject, span string) (health.History, error) {
	s.requests = append(s.requests, subject)
	if span != "6h" {
		return health.History{}, health.ErrRange
	}
	return health.History{}, s.err
}

func TestWorkloadHealthRequiresProductRead(t *testing.T) {
	t.Parallel()
	for path, kind := range map[string]string{"targets": "target", "promotion-stages": "stage"} {
		t.Run(kind, func(t *testing.T) {
			service := &recordingHealthService{}
			auth := &recordingProductAuthenticationService{}
			handler := NewHTTP(Dependencies{Health: service, ProductAuthentication: auth}, HTTPOptions{})
			id := uuid.New()
			suffix := ""
			get := func(token string, status int) *httptest.ResponseRecorder {
				t.Helper()
				url := "/api/v1/" + path + "/" + id.String() + "/health" + suffix
				request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
				if token != "" {
					request.Header.Set("Authorization", "Bearer "+token)
				}
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				if response.Code != status {
					t.Fatalf("status = %d, want %d: %s", response.Code, status, response.Body)
				}
				return response
			}
			get("", http.StatusUnauthorized)
			suffix = "/history?range=6h"
			get("", http.StatusUnauthorized)
			auth.authentication = productAuthentication(productidentity.RoleAdmin, productidentity.AuthenticationMethodAPIKey,
				[]productidentity.Scope{productidentity.ScopeRunsWrite})
			get("slipramp_key_test", http.StatusForbidden)
			suffix = ""
			get("slipramp_key_test", http.StatusForbidden)
			if len(service.requests) != 0 {
				t.Fatal("unauthorized request reached Health storage")
			}

			auth.authentication = productAuthentication(productidentity.RoleViewer, productidentity.AuthenticationMethodAPIKey,
				[]productidentity.Scope{productidentity.ScopeRead})
			response := get("slipramp_key_test", http.StatusOK)
			var summary health.Summary
			if err := json.Unmarshal(response.Body.Bytes(), &summary); err != nil ||
				summary.State != "unconfigured" || summary.Metrics == nil {
				t.Fatalf("summary = %s, %v", response.Body, err)
			}
			if len(service.requests) != 1 || service.requests[0] != (health.Subject{Type: kind, ID: id}) {
				t.Fatalf("subject = %#v", service.requests)
			}
			auth.authentication = productAuthentication(
				productidentity.RoleViewer, productidentity.AuthenticationMethodWebSession, nil,
			)
			suffix = "/history?range=6h"
			get("session", http.StatusOK)
			if service.requests[1] != service.requests[0] {
				t.Fatal("history and summary requested different subjects")
			}
			suffix = "/history?range=365d"
			get("session", http.StatusBadRequest)
			suffix = "/history?range=6h"
			service.err = health.ErrUnavailable
			get("session", http.StatusConflict)
			service.err = health.ErrSubjectNotFound
			get("session", http.StatusNotFound)
			suffix = ""
			get("session", http.StatusNotFound)
		})
	}
}
