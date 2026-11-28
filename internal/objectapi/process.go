package objectapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	rand "math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"time"
)

// ServeHTTP serves the object API on a loopback network address.
func ServeHTTP(ctx context.Context, repo Repository, address string, output io.Writer) error {
	listener, err := listenLoopbackWith(address, net.Listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	if _, err := fmt.Fprintln(output, "http://"+listener.Addr().String()); err != nil {
		return err
	}
	server := &http.Server{Handler: Handler(repo), ReadHeaderTimeout: 30 * time.Second}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	select {
	case err = <-finished:
	case <-ctx.Done():
	}
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
		err = nil
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e := server.Shutdown(shutdown); e != nil {
		server.Close()
		err = errors.Join(err, e)
	}
	return err
}

// ValidateListenAddress validates an HTTP listener without opening a socket.
func ValidateListenAddress(address string) error {
	_, port, err := parseLoopbackAddress(address)
	if err != nil {
		return err
	}
	_, err = net.LookupPort("tcp", port)
	return err
}

func parseLoopbackAddress(address string) (host, port string, err error) {
	host, port, err = net.SplitHostPort(address)
	if err != nil {
		return "", "", err
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return "", "", errors.New("HTTP listener must use a loopback IP address")
	}
	return host, port, nil
}

func listenLoopbackWith(address string, listen func(string, string) (net.Listener, error)) (net.Listener, error) {
	host, port, err := parseLoopbackAddress(address)
	if err != nil {
		return nil, err
	}
	if port != "0" {
		return listen("tcp", address)
	}
	const first, count = 49152, 16384
	start := rand.IntN(count)
	for i := 0; i < count; i++ {
		l, err := listen("tcp", net.JoinHostPort(host, strconv.Itoa(first+(start+i)%count)))
		if err == nil {
			return l, nil
		}
		if !portUnavailable(err) {
			return nil, err
		}
	}
	return nil, errors.New("no available loopback port in 49152–65535")
}
