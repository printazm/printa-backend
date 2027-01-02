package auth

import (
	"github.com/go-chi/chi/v5"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestGoogleCallbackRoutes(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_REDIRECT_URL", "https://api.printa.cloud/auth/google/callback")
	if googleCallbackURL() != "https://api.printa.cloud/auth/google/callback" {
		t.Fatal("unexpected callback")
	}
	for _, path := range []string{"/auth/google/callback", "/api/v1/auth/google/callback"} {
		service := &oauthStubService{callback: &OAuthCallbackResponse{RedirectURI: "https://app.printa.co.zm/auth/google/callback", Token: "test"}}
		router := chi.NewRouter()
		NewHandler(service).RegisterRoutes(router)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?state=test&code=test-code", nil))
		if w.Code != http.StatusFound || service.gotCode != "test-code" {
			t.Fatalf("%s returned %d", path, w.Code)
		}
	}
}

func TestGoogleCallbackConfiguration(t *testing.T) {
	t.Setenv("GOOGLE_OAUTH_REDIRECT_URL", "")
	if googleCallbackURL() != "https://api.printa.cloud/auth/google/callback" {
		t.Fatal("wrong default Google callback")
	}
	const local = "http://localhost:8080/auth/google/callback"
	t.Setenv("GOOGLE_OAUTH_REDIRECT_URL", local)
	if googleCallbackURL() != local {
		t.Fatal("callback override ignored")
	}
}

func TestGoogleFailureRedirect(t *testing.T) {
	msg := googleExchangeError([]byte(`{"error":"invalid_client","error_description":"private detail"}`)).Error()
	if msg != "Google sign-in is unavailable because the app credentials were rejected. Please contact support." {
		t.Fatal(msg)
	}
	w := httptest.NewRecorder()
	redirectWithError(w, httptest.NewRequest("GET", "/", nil), "http://localhost:8080/auth/google/callback", msg+" & retry")
	v, err := url.ParseQuery(strings.SplitN(w.Header().Get("Location"), "#", 2)[1])
	if err != nil || v.Get("error") != msg+" & retry" {
		t.Fatal(v, err)
	}
}
