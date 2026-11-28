package objectapi

import (
	"errors"
	"net"
	"strconv"
	"syscall"
	"testing"
)

func TestLoopbackPortRangeAndRetry(t *testing.T) {
	seen := map[string]bool{}
	exhausted := errors.New("stop after retry")
	_, err := listenLoopbackWith("127.0.0.1:0", func(network, address string) (net.Listener, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatal(err)
		}
		n, err := strconv.Atoi(port)
		if err != nil {
			t.Fatal(err)
		}
		if network != "tcp" || host != "127.0.0.1" || n < 49152 || n > 65535 {
			t.Fatalf("invalid listener: %s %s", network, address)
		}
		if seen[address] {
			t.Fatal("retried occupied port")
		}
		seen[address] = true
		if len(seen) == 4 {
			return nil, exhausted
		}
		return nil, &net.OpError{Op: "listen", Err: syscall.EADDRINUSE}
	})
	if !errors.Is(err, exhausted) || len(seen) != 4 {
		t.Fatalf("wrong retry behavior: %v, %d", err, len(seen))
	}
}
func TestLoopbackRejectsExternalAddress(t *testing.T) {
	for _, address := range []string{"0.0.0.0:55000", "192.0.2.1:55000", "[::]:55000"} {
		_, err := listenLoopbackWith(address, func(string, string) (net.Listener, error) { t.Fatal("external bind attempted"); return nil, nil })
		if err == nil {
			t.Fatal("external address accepted")
		}
	}
}
func TestLoopbackPermissionErrorIsNotRetried(t *testing.T) {
	calls := 0
	_, err := listenLoopbackWith("127.0.0.1:0", func(string, string) (net.Listener, error) { calls++; return nil, syscall.EACCES })
	if !errors.Is(err, syscall.EACCES) || calls != 1 {
		t.Fatalf("%v after %d calls", err, calls)
	}
}
