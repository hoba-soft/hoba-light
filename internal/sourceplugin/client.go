package sourceplugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/rpc"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type Connect func(context.Context) (*Client, error)

type Client struct {
	rpc  *rpc.Client
	stop func() bool
	wait func() error
}

func newClient(ctx context.Context, conn io.ReadWriteCloser, wait func() error) *Client {
	client := rpc.NewClient(conn)
	return &Client{rpc: client, stop: context.AfterFunc(ctx, func() { _ = client.Close() }), wait: wait}
}

func Embedded(ctx context.Context) (*Client, error) {
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ServeFS(server)
	}()
	return newClient(ctx, client, func() error { <-done; return nil }), nil
}

// ExternalFS resolves the plugin beside the agent executable, including when
// the agent is invoked through a symlink.
func ExternalFS(ctx context.Context) (*Client, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return nil, err
	}
	name := "hobalight-plugin-fs"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(filepath.Dir(executable), name)
	cmd := exec.CommandContext(ctx, path)
	cmd.Stderr = os.Stderr
	// The filesystem plugin needs no agent configuration or passwords.
	cmd.Env = []string{}
	for _, variable := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(variable), "HOBALIGHT_") {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, fmt.Errorf("start filesystem plugin %q: %w", path, err)
	}
	return newClient(ctx, &stdio{input, output}, cmd.Wait), nil
}

type stdio struct {
	io.WriteCloser
	io.ReadCloser
}

func (p *stdio) Close() error {
	return errors.Join(p.WriteCloser.Close(), p.ReadCloser.Close())
}

func (c *Client) Close() error {
	c.stop()
	_ = c.rpc.Close()
	return c.wait()
}

func (c *Client) Scan(req ScanRequest) (root ScanRoot, err error) {
	err = c.rpc.Call(method+"Scan", req, &root)
	return
}

func (c *Client) Next() (reply ScanReply, err error) {
	err = c.rpc.Call(method+"Next", struct{}{}, &reply)
	return
}

func (c *Client) Open(id uint64) (*File, error) {
	if err := c.rpc.Call(method+"Open", id, &struct{}{}); err != nil {
		return nil, err
	}
	return &File{client: c.rpc, id: id}, nil
}

type File struct {
	client *rpc.Client
	id     uint64
	buffer []byte
	eof    bool
}

func (f *File) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(f.buffer) == 0 {
		if f.eof {
			return 0, io.EOF
		}
		var reply ReadReply
		if err := f.client.Call(method+"Read", f.id, &reply); err != nil {
			return 0, err
		}
		f.buffer, f.eof = reply.Data, reply.EOF
		if len(f.buffer) == 0 {
			if f.eof {
				return 0, io.EOF
			}
			return 0, io.ErrNoProgress
		}
	}
	n := copy(p, f.buffer)
	f.buffer = f.buffer[n:]
	return n, nil
}

func (f *File) Check() error {
	return f.client.Call(method+"Check", f.id, &struct{}{})
}

func (f *File) Close() error {
	return f.client.Call(method+"Close", f.id, &struct{}{})
}
