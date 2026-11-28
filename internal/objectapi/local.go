package objectapi

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// LocalHTTP uses the real HTTP client and server over in-memory connections.
// Requests, streaming bodies, statuses and cancellation are identical to TCP;
// only connection creation differs. There are no sockets or port allocations.
func LocalHTTP(repo Repository) (*http.Client, func()) {
	listener := &memoryListener{connections: make(chan net.Conn), closed: make(chan struct{})}
	var connections sync.WaitGroup
	server := &http.Server{Handler: Handler(repo), ReadHeaderTimeout: 10 * time.Second,
		ConnState: func(_ net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				connections.Add(1)
			case http.StateClosed, http.StateHijacked:
				connections.Done()
			}
		}}
	transport := &http.Transport{DialContext: listener.dial, MaxIdleConns: 100, MaxIdleConnsPerHost: 100}
	done := make(chan struct{})
	go func() { defer close(done); server.Serve(listener) }()
	var once sync.Once
	closeAll := func() {
		once.Do(func() { transport.CloseIdleConnections(); server.Close(); listener.Close(); <-done; connections.Wait() })
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Minute}, closeAll
}

type memoryListener struct {
	connections chan net.Conn
	closed      chan struct{}
	once        sync.Once
}

func (l *memoryListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.connections:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *memoryListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *memoryListener) Addr() net.Addr { return memoryAddr{} }
func (l *memoryListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.connections <- server:
		return client, nil
	case <-ctx.Done():
		client.Close()
		server.Close()
		return nil, ctx.Err()
	case <-l.closed:
		client.Close()
		server.Close()
		return nil, net.ErrClosed
	}
}

type memoryAddr struct{}

func (memoryAddr) Network() string { return "memory" }
func (memoryAddr) String() string  { return "storage.local" }
