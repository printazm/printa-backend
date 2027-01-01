package comms

import (
	"io"
	"net/mail"
	"strings"
	"testing"
)

func TestPlainTextEmailIsNotSentAsHTML(t *testing.T) {
	a := &EmailAdapter{}
	raw := a.buildSMTPMessage(Message{
		Recipient: "a@example.com",
		Subject:   "Café\r\nBcc: victim@example.com",
		Body:      "Line one\nLine two <a href='http://x.example'>click</a>",
	}, "no-reply@printa.co.zm")

	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("Content-Type = %q, want text/plain", got)
	}
	if m.Header.Get("Bcc") != "" {
		t.Fatal("subject was able to add a header")
	}
	body, _ := io.ReadAll(m.Body)
	if !strings.Contains(string(body), "Line one\nLine two") {
		t.Fatalf("line breaks lost: %q", body)
	}
}

func TestHTMLEmailStaysHTML(t *testing.T) {
	raw := (&EmailAdapter{}).buildSMTPMessage(Message{Recipient: "a@example.com", Subject: "Reset", Body: "text", HTMLBody: "<p>hi</p>"}, "no-reply@printa.co.zm")
	if !strings.Contains(raw, "text/html") || !strings.HasSuffix(raw, "<p>hi</p>") {
		t.Fatalf("unexpected HTML email: %q", raw)
	}
}
