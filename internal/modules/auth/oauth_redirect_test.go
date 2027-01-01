package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type oauthStubService struct {
	authServiceStub
	startErr    error
	callback    *OAuthCallbackResponse
	callbackErr error
	gotCode     string
}

func (s *oauthStubService) GoogleAuthURL(context.Context, OAuthStartRequest) (string, error) {
	return "", s.startErr
}

func (s *oauthStubService) HandleGoogleCallback(_ context.Context, code, _ string) (*OAuthCallbackResponse, error) {
	s.gotCode = code
	return s.callback, s.callbackErr
}

func TestGoogleStartErrorRedirectsToTrustedFrontend(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_ALLOWED_REDIRECTS", "")
	h := NewHandler(&oauthStubService{startErr: errors.New("Google OAuth is not configured")})
	target := "https://vendor.printa.co.zm/auth/google/callback"
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/start?redirect_uri="+url.QueryEscape(target), nil)
	rec := httptest.NewRecorder()

	h.googleStart(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	location := rec.Header().Get("Location")
	if !strings.HasPrefix(location, target+"#error=") {
		t.Fatalf("Location = %q, want redirect to %s with error fragment", location, target)
	}
}

func TestGoogleStartErrorDoesNotRedirectToUntrustedHost(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_ALLOWED_REDIRECTS", "")
	h := NewHandler(&oauthStubService{startErr: errors.New("Google OAuth is not configured")})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/start?redirect_uri="+url.QueryEscape("https://evil.example/cb"), nil)
	rec := httptest.NewRecorder()

	h.googleStart(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestGoogleCallbackCancelRedirectsBackWithError(t *testing.T) {
	target := "https://app.printa.co.zm/auth/google/callback"
	stub := &oauthStubService{
		callback:    &OAuthCallbackResponse{RedirectURI: target},
		callbackErr: errors.New("Google sign-in was cancelled"),
	}
	h := NewHandler(stub)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/google/callback?error=access_denied&state=abc&code=ignored", nil)
	rec := httptest.NewRecorder()

	h.googleCallback(rec, req)

	if stub.gotCode != "" {
		t.Fatalf("code passed to service = %q, want empty when Google returned an error", stub.gotCode)
	}
	if rec.Code != http.StatusFound || !strings.HasPrefix(rec.Header().Get("Location"), target+"#error=") {
		t.Fatalf("got %d Location=%q, want redirect to %s with error fragment", rec.Code, rec.Header().Get("Location"), target)
	}
}
