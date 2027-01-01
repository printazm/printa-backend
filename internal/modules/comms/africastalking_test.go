package comms

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAfricasTalkingAcceptance(t *testing.T) {
	t.Setenv("TWILIO_SID", "")
	t.Setenv("AT_API_KEY", "")
	t.Setenv("AT_USERNAME", "")
	t.Setenv("AFRICASTALKING_API_KEY", "test-only")
	t.Setenv("AFRICASTALKING_USERNAME", "test-user")
	prev := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = prev })
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"SMSMessageData":{"Recipients":[{"statusCode":101,"messageId":"provider-id"}]}}`, "provider-id"},
		{`{"SMSMessageData":{"Recipients":[{"statusCode":102,"messageId":"queued"}]}}`, "queued"},
		{`{"SMSMessageData":{"Recipients":[{"statusCode":402,"messageId":"none"}]}}`, ""},
		{`{"SMSMessageData":{"Recipients":[]}}`, ""},
		{"invalid", ""},
	} {
		http.DefaultClient = &http.Client{Transport: pushTestTransport(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("apiKey") != "test-only" || r.FormValue("username") != "test-user" || r.FormValue("message") != "test" || r.FormValue("to") != "+260000000000" {
				t.Fatal("wrong outbound SMS request")
			}
			return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		got, err := NewSMSAdapter().Send(context.Background(), Message{Recipient: "+260000000000", Body: "test"})
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Fatalf("got %q, err %v", got, err)
		}
	}
}

func TestSMSRequiresCompleteProviderCredentials(t *testing.T) {
	for _, a := range []*SMSAdapter{{}, {TwilioSID: "partial"}, {ATUsername: "user", ATAPIKey: " "}} {
		id, err := a.Send(context.Background(), Message{Body: "test"})
		if a.Configured() || id != "" || err == nil {
			t.Fatal("unconfigured provider claimed SMS acceptance")
		}
	}
}
