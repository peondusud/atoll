package alerts

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A token or a password of a channel is read with a limit, and what is no regular file, a FIFO among them, is refused
// without waiting for a writer, which would hold the alerts for good (specs.md §23).
func TestATokenIsReadWithALimit(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("a", maxToken+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readToken(big); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("a file past the limit: %v", err)
	}
	fits := filepath.Join(dir, "fits")
	if err := os.WriteFile(fits, []byte(strings.Repeat("a", maxToken-1)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readToken(fits); err != nil || len(got) != maxToken-1 {
		t.Errorf("a file at the limit: %d bytes, %v", len(got), err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readToken(fifo)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a FIFO was read")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a FIFO held the reader")
	}
}

// unreadAddresses are what follows the scheme in addresses the configuration's schema takes, as they hold no space,
// and that net/url does not read: an escape that is none, a port that is no number, a password whose "/" makes a port
// of its start, a bracket never closed, a control character. Each holds s3cret where a topic, a password or a user
// would be, and names a host that no resolver knows.
var unreadAddresses = []string{
	"://alerts.invalid/s3cret-t%zzopic",
	"://user:s3cret@alerts.invalid:port/topic",
	"://user:s3cret/more@alerts.invalid/topic",
	"://[::1/s3cret",
	"://alerts.invalid/s3cret\x7f",
}

// An address a channel cannot read is never quoted in its error, whole or in part: the topic of a ntfy server is its
// secret, and an address may hold a user and a password. The error names the key of the configuration that holds it
// (specs.md §23, §24.4; docs/threat-model.md).
func TestAnAddressAChannelCannotReadIsNotShown(t *testing.T) {
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("tk"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &Message{Key: "k", Title: "t", Body: "b", Priority: 3}
	for _, rest := range unreadAddresses {
		for _, c := range []Channel{
			&Ntfy{URL: "https" + rest},
			&Gotify{URL: "https" + rest, TokenFile: token},
			&SMTP{URL: "smtp" + rest + "?from=a@b.invalid&to=c@d.invalid"},
		} {
			err := c.Send(t.Context(), m)
			if err == nil {
				t.Fatalf("%s: an alert went to %q", c.Name(), rest)
			}
			if strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), c.Name()) {
				t.Errorf("%s: the error shows its address, or does not name its key: %v", c.Name(), err)
			}
		}
	}
}
