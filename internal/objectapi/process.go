package objectapi

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	rand "math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Child runs a separate storage executable. Both transports carry identical HTTP.
func Child(ctx context.Context, binary string, args []string, transport string, stderr io.Writer) (*Client, func() error, error) {
	if transport != "pipe" && transport != "tcp" {
		return nil, nil, errors.New("transport must be pipe or tcp")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	// Close stdin to stop a child gracefully. Killing the process directly
	// when an API request is canceled can leave its repository write marker.
	cmd := exec.Command(binary, args...)
	cmd.Stderr = stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, nil, err
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	var once sync.Once
	var stopErr error
	stop := func() error {
		once.Do(func() {
			input.Close()
			select {
			case stopErr = <-finished:
			case <-time.After(5 * time.Second):
				cmd.Process.Kill()
				stopErr = <-finished
			}
			output.Close()
		})
		return stopErr
	}
	if transport == "tcp" {
		line := make(chan string, 1)
		go func() { text, _ := bufio.NewReader(output).ReadString('\n'); line <- strings.TrimSpace(text) }()
		var address string
		select {
		case address = <-line:
		case <-ctx.Done():
			stop()
			return nil, nil, ctx.Err()
		case <-time.After(10 * time.Second):
			stop()
			return nil, nil, errors.New("storage startup timed out")
		}
		client, e := New(address)
		if e != nil {
			stop()
			return nil, nil, fmt.Errorf("storage did not announce an HTTP address: %w", e)
		}
		client.Context = ctx
		return client, func() error { client.HTTP.CloseIdleConnections(); return stop() }, nil
	}
	conn := newStreamConn(output, input)
	dialed := false
	var mu sync.Mutex
	wire := &http.Transport{MaxConnsPerHost: 1, MaxIdleConnsPerHost: 1, DialContext: func(context.Context, string, string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		if dialed {
			return nil, errors.New("storage pipe connection closed")
		}
		dialed = true
		return conn, nil
	}}
	client, _ := New("http://storage.pipe")
	client.HTTP = &http.Client{Transport: wire, Timeout: 30 * time.Minute}
	client.Context = ctx
	return client, func() error { wire.CloseIdleConnections(); conn.Close(); return stop() }, nil
}

// Serve owns the server side of either stdio HTTP or loopback HTTP. stdin EOF
// terminates the child HTTP server when its parent exits normally.
func Serve(ctx context.Context, repo Repository, transport, address string, input *os.File, output *os.File, watchParent bool) error {
	var listener net.Listener
	switch transport {
	case "pipe":
		listener = &singleListener{conn: newStreamConn(input, output)}
	case "tcp":
		var err error
		listener, err = listenLoopback(address)
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintln(output, "http://"+listener.Addr().String()); err != nil {
			listener.Close()
			return err
		}
	default:
		return errors.New("transport must be pipe or tcp")
	}
	server := &http.Server{Handler: Handler(repo), ReadHeaderTimeout: 30 * time.Second}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	parentDone := make(chan struct{})
	if transport == "tcp" && watchParent {
		go func() { io.Copy(io.Discard, input); close(parentDone) }()
	}
	var err error
	select {
	case err = <-finished:
	case <-ctx.Done():
	case <-parentDone:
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
	listener.Close()
	return err
}
func listenLoopback(address string) (net.Listener, error) {
	return listenLoopbackWith(address, net.Listen)
}

// ValidateServeOptions validates command arguments without opening a listener.
func ValidateServeOptions(transport, address string) error {
	switch transport {
	case "pipe":
		return nil
	case "tcp":
		_, port, err := parseLoopbackAddress(address)
		if err != nil {
			return err
		}
		_, err = net.LookupPort("tcp", port)
		return err
	default:
		return errors.New("transport must be pipe or tcp")
	}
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

type streamConn struct {
	reader io.ReadCloser
	writer io.WriteCloser
	closed chan struct{}
	once   sync.Once
}

func newStreamConn(r io.ReadCloser, w io.WriteCloser) *streamConn {
	return &streamConn{reader: r, writer: w, closed: make(chan struct{})}
}
func (c *streamConn) Read(p []byte) (int, error)  { return c.reader.Read(p) }
func (c *streamConn) Write(p []byte) (int, error) { return c.writer.Write(p) }
func (c *streamConn) Close() error {
	c.once.Do(func() { c.reader.Close(); c.writer.Close(); close(c.closed) })
	return nil
}
func (c *streamConn) LocalAddr() net.Addr              { return memoryAddr{} }
func (c *streamConn) RemoteAddr() net.Addr             { return memoryAddr{} }
func (c *streamConn) SetDeadline(time.Time) error      { return nil }
func (c *streamConn) SetReadDeadline(time.Time) error  { return nil }
func (c *streamConn) SetWriteDeadline(time.Time) error { return nil }

type singleListener struct {
	conn     *streamConn
	accepted bool
	mu       sync.Mutex
}

func (l *singleListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	first := !l.accepted
	l.accepted = true
	l.mu.Unlock()
	if first {
		return l.conn, nil
	}
	<-l.conn.closed
	return nil, net.ErrClosed
}
func (l *singleListener) Close() error   { return l.conn.Close() }
func (l *singleListener) Addr() net.Addr { return memoryAddr{} }
