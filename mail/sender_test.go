package mail

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// Runs offline: attaching a missing file fails before any SMTP connection is made.
func TestSendEmailMissingAttachment(t *testing.T) {
	sender := NewGmailSender("Simple Bank", "sender@example.com", "unused")

	err := sender.SendEmail(
		"subject",
		"<p>body</p>",
		[]string{"to@example.com"},
		nil, nil,
		[]string{"does-not-exist.txt"},
	)
	require.Error(t, err)
	require.Contains(t, err.Error(), "failed to attach file")
}

// Sends a real email. Skipped unless these env vars are set:
//
//	EMAIL_SENDER_ADDRESS=you@gmail.com EMAIL_SENDER_PASSWORD=<app password> go test ./mail -run TestSendEmailWithGmail -v
func TestSendEmailWithGmail(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}

	address := os.Getenv("EMAIL_SENDER_ADDRESS")
	password := os.Getenv("EMAIL_SENDER_PASSWORD")
	if address == "" || password == "" {
		t.Skip("EMAIL_SENDER_ADDRESS / EMAIL_SENDER_PASSWORD not set; skipping real send")
	}

	sender := NewGmailSender("Simple Bank", address, password)

	err := sender.SendEmail(
		"A test email",
		`<h1>Hello world</h1><p>This is a test message from Simple Bank</p>`,
		[]string{address},
		nil, nil,
		[]string{"../README.md"},
	)
	require.NoError(t, err)
}
