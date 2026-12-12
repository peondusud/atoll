package notify

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/peondusud/atoll/internal/config"
)

// A media server's token or key is read with a limit, and what is no regular file, a FIFO among them, is refused
// without waiting for a writer, which would hold a notification for good (specs.md §21.5).
func TestASecretIsReadWithALimit(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("a", maxSecret+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSecret(big); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Errorf("a file past the limit: %v", err)
	}
	fits := filepath.Join(dir, "fits")
	if err := os.WriteFile(fits, []byte(strings.Repeat("a", maxSecret-1)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readSecret(fits); err != nil || len(got) != maxSecret-1 {
		t.Errorf("a file at the limit: %d bytes, %v", len(got), err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readSecret(fifo)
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

// An address a media server is set with that net/url does not read, though the configuration's schema takes it, as it
// holds no space, is never quoted in the error, whole or in part: it may hold a user and a password. The error names
// the key of the configuration that holds it (specs.md §21.5, §24.4; docs/threat-model.md). Each address holds s3cret
// where a password, a user or a token would be, and names a host that no resolver knows.
func TestAnAddressAMediaServerCannotReadIsNotShown(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("k"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, rest := range []string{
		"://media.invalid/s3cret-t%zzoken",
		"://user:s3cret@media.invalid:port",
		"://user:s3cret/more@media.invalid",
		"://[::1/s3cret",
		"://media.invalid/s3cret\x7f",
	} {
		for _, s := range []Server{
			&Plex{URL: "http" + rest, TokenFile: key, ViewMount: "/srv/pool"},
			&MediaBrowser{Kind: config.Jellyfin, URL: "http" + rest, KeyFile: key, ViewMount: "/srv/pool"},
			&MediaBrowser{Kind: config.Emby, URL: "http" + rest, KeyFile: key, ViewMount: "/srv/pool"},
		} {
			_, scanned := s.Scan(t.Context(), []string{"Films"})
			for _, err := range []error{s.Check(t.Context()), scanned} {
				if err == nil {
					t.Fatalf("%s: a request went to %q", s.Name(), rest)
				}
				if strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), s.Name()+".url") {
					t.Errorf("%s: the error shows its address, or does not name its key: %v", s.Name(), err)
				}
			}
		}
	}
}
