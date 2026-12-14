//go:build darwin || linux

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func TestRestorePasswordInterrupt(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required to drive a pseudoterminal")
	}
	c := newCLI(t)
	password := "prompt secret"
	profile, err := objectcrypto.NewProfile(password)
	must(t, err)
	config := filepath.Join(c.storage, "encrypted.yaml")
	yamlFile(t, config, Config{Encryption: &profile})
	writeFile(t, filepath.Join(c.source, "file"), []byte("contents"))
	if out, err := c.command(map[string]string{"HOBALIGHT_PASSWORD": password}, "--config", config, "backup", c.source); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	id := c.ids('S')[0]
	const drive = `
import os, pty, select, signal, sys, termios, time
action, prompt = sys.argv[1:3]
pid, master = pty.fork()
if pid == 0:
    os.execv(sys.argv[3], sys.argv[3:])
output = b""
deadline = time.monotonic() + 6
try:
    while prompt.encode() not in output:
        if time.monotonic() > deadline:
            raise TimeoutError(output)
        if select.select([master], [], [], .1)[0]:
            output += os.read(master, 8192)
    assert not termios.tcgetattr(master)[3] & termios.ECHO
    os.write(master, b"prompt secret")
    if action == "INT":
        os.write(master, b"\x03")
    elif action == "TERM":
        os.kill(pid, signal.SIGTERM)
    else:
        os.write(master, b"\r")
    deadline = time.monotonic() + 3
    while True:
        if time.monotonic() > deadline:
            raise TimeoutError(output)
        if select.select([master], [], [], .05)[0]:
            try:
                output += os.read(master, 8192)
            except OSError:
                pass
        done, status = os.waitpid(pid, os.WNOHANG)
        if done:
            pid = None
            break
    while select.select([master], [], [], 0)[0]:
        try:
            tail = os.read(master, 8192)
        except OSError:
            break
        if not tail:
            break
        output += tail
    assert b"prompt secret" not in output, output
    assert termios.tcgetattr(master)[3] & termios.ECHO, output
    if action == "success":
        assert status == 0, output
    else:
        assert os.WIFEXITED(status) and os.WEXITSTATUS(status) == 1, output
        assert b"restore interrupted" in output, output
finally:
    if pid:
        os.kill(pid, signal.SIGKILL)
        os.waitpid(pid, 0)
`
	for _, command := range []string{"restore", "restore-to"} {
		for _, action := range []string{"INT", "TERM", "ask", "success"} {
			t.Run(command+"/"+action, func(t *testing.T) {
				args := []string{"-c", drive, action, "(empty to skip): ", testBinary}
				if action == "ask" {
					args[2] = "TERM"
					args[3] = "Encryption password: "
					args = append(args, "--ask-password")
				}
				args = append(args, command, id)
				dest := filepath.Join(c.root, "hobalight_restore", id[:8])
				if command == "restore-to" {
					dest = filepath.Join(c.root, "explicit")
					args = append(args, ".", dest)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, python, args...)
				cmd.Dir = c.root
				for _, entry := range os.Environ() {
					if !strings.HasPrefix(strings.ToUpper(entry), "HOBALIGHT_") {
						cmd.Env = append(cmd.Env, entry)
					}
				}
				cmd.Env = append(cmd.Env, "HOME="+filepath.Join(c.root, "home"))
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("PTY: %v\n%s", err, out)
				}
				if action == "success" {
					assertTree(t, dest, map[string][]byte{"file": []byte("contents")})
				} else if _, err := os.Stat(dest); !os.IsNotExist(err) {
					t.Fatalf("unexpected destination: %v", err)
				}
			})
		}
	}
}
