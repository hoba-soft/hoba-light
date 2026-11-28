package objectapi

import (
	"net"
	"testing"

	"golang.org/x/sys/windows"
)

func TestExcludedWindowsPortIsRetried(t *testing.T) {
	calls := 0
	_, err := listenLoopbackWith("127.0.0.1:0", func(string, string) (net.Listener, error) {
		calls++
		if calls == 1 {
			return nil, &net.OpError{Op: "listen", Err: windows.WSAEACCES}
		}
		return nil, windows.ERROR_ACCESS_DENIED
	})
	if err == nil || calls != 2 {
		t.Fatalf("excluded-port retry: %d calls, %v", calls, err)
	}
}
