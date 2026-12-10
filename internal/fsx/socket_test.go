package fsx

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// wrappedConn gives the connection it wraps, as a listener that caps its connections does (cmd/atoll/apilimit.go).
type wrappedConn struct{ net.Conn }

func (w wrappedConn) NetConn() net.Conn { return w.Conn }

// selfConn gives itself as the connection it wraps.
type selfConn struct{ net.Conn }

func (s selfConn) NetConn() net.Conn { return s }

// PeerOf gives the account, the group and the process that connected to the local API's socket, as the kernel
// recorded them (SO_PEERCRED), through a wrapper that gives its connection; and nothing for a TCP connection, or for a
// wrapper that never ends (specs.md §25.1).
func TestPeerOf(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.sock")
	l, err := ListenSocket(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- c
	}()
	client, err := (&net.Dialer{}).DialContext(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	server, ok := <-accepted
	if !ok {
		t.Fatal("no connection accepted")
	}
	defer func() { _ = server.Close() }()
	want := Peer{UID: uint32(os.Geteuid()), GID: uint32(os.Getegid()), PID: int32(os.Getpid())} //nolint:gosec // this process's own ids
	for _, c := range []net.Conn{server, wrappedConn{server}, wrappedConn{wrappedConn{server}}} {
		if got, ok := PeerOf(c); !ok || got != want {
			t.Errorf("PeerOf(%T) = %+v, %v, want %+v", c, got, ok, want)
		}
	}

	tcp, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tcp.Close() }()
	go func() {
		if c, err := tcp.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	over, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = over.Close() }()
	for _, c := range []net.Conn{over, wrappedConn{over}, selfConn{server}, nil, wrappedConn{}} {
		if got, ok := PeerOf(c); ok {
			t.Errorf("PeerOf(%T) = %+v", c, got)
		}
	}
}

// A socket something still listens on is another daemon's, not one an earlier run left: it stays, and that daemon
// still answers at its path. One nothing listens on is replaced (specs.md §25.1). The socket was replaced on its type
// alone: a second daemon with the same api.socket took the first's place, which then answered nobody.
func TestListenSocketLeavesASocketThatStillAnswers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "api.sock")
	first, err := ListenSocket(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Close() }()
	if second, err := ListenSocket(t.Context(), path); err == nil {
		_ = second.Close()
		t.Error("a socket that still answers was replaced")
	}
	// The first still answers there: what is written at the path reaches it.
	got := make(chan string, 1)
	go func() {
		for {
			c, err := first.Accept()
			if err != nil {
				got <- "accept: " + err.Error()
				return
			}
			data, _ := io.ReadAll(c)
			_ = c.Close()
			if len(data) > 0 {
				got <- string(data)
				return
			}
		}
	}()
	client, err := (&net.Dialer{}).DialContext(t.Context(), "unix", path)
	if err != nil {
		t.Fatalf("the first listener's path: %v", err)
	}
	if _, err := client.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	_ = client.Close()
	if text := <-got; text != "x" {
		t.Errorf("the first listener read %q", text)
	}

	// What an earlier run left: a socket nobody listens on.
	stale := filepath.Join(t.TempDir(), "api.sock")
	old, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	old.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = old.Close()
	l, err := ListenSocket(t.Context(), stale)
	if err != nil {
		t.Fatalf("a socket nobody listens on: %v", err)
	}
	_ = l.Close()
}

// A socket that neither takes a connection nor refuses it says nothing of who listens on it: it stays, as anything
// else at the path does, and the answer comes at once (specs.md §25.1). One of another kind that something reads, and
// one whose queue of connections is full.
func TestListenSocketLeavesASocketThatDoesNotSay(t *testing.T) {
	t.Run("of another kind", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "api.sock")
		other, err := (&net.ListenConfig{}).ListenPacket(t.Context(), "unixgram", path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = other.Close() }()
		if l, err := ListenSocket(t.Context(), path); err == nil {
			_ = l.Close()
			t.Error("a socket of another kind, read by something, was replaced")
		}
		if st, err := os.Lstat(path); err != nil || st.Mode().Type() != os.ModeSocket {
			t.Errorf("the socket at the path: %v", err)
		}
	})
	t.Run("its queue full", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "api.sock")
		fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = unix.Close(fd) }()
		if err := unix.Bind(fd, &unix.SockaddrUnix{Name: path}); err != nil {
			t.Fatal(err)
		}
		if err := unix.Listen(fd, 0); err != nil {
			t.Fatal(err)
		}
		// Connections nobody accepts, until the queue takes no more.
		full := false
		for range 16 {
			c, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = unix.Close(c) }()
			if err := unix.Connect(c, &unix.SockaddrUnix{Name: path}); err != nil {
				full = errors.Is(err, unix.EAGAIN)
				break
			}
		}
		if !full {
			t.Fatal("the queue never filled")
		}
		began := time.Now()
		if l, err := ListenSocket(t.Context(), path); err == nil {
			_ = l.Close()
			t.Error("a socket whose queue is full was replaced")
		}
		if waited := time.Since(began); waited > 5*time.Second {
			t.Errorf("waited %s for a socket that does not say", waited)
		}
		if st, err := os.Lstat(path); err != nil || st.Mode().Type() != os.ModeSocket {
			t.Errorf("the socket at the path: %v", err)
		}
	})
}
