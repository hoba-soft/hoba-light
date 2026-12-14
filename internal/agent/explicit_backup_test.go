package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gopkg.in/yaml.v3"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

func TestExplicitBackupRejectsConflictsBeforeScan(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "child")
	file := filepath.Join(child, "data")
	writeFile(t, file, []byte("data"))
	alias := filepath.Join(t.TempDir(), "alias")
	linkErr := os.Symlink(child, alias)
	enabled := true
	pending := &objectcrypto.Profile{Enabled: &enabled}
	key, err := objectcrypto.NewProfile("test")
	must(t, err)
	for _, tc := range []struct {
		name, target, protected string
		profile                 *objectcrypto.Profile
	}{
		{"pending child", root, child, pending},
		{"pending duplicate", child, child, pending},
		{"initialized duplicate", child, child, &key},
		{"aliased nearest ancestor", file, alias, &key},
		{"aliased pending root", child, alias, pending},
	} {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%t", tc.name, reverse), func(t *testing.T) {
				if tc.protected == alias && linkErr != nil {
					t.Skip(linkErr)
				}
				dirs := []config.Source{{Path: child}, {Path: tc.protected, Encryption: tc.profile}}
				if tc.target == root {
					dirs[0].Path = root
				}
				if reverse {
					dirs[0], dirs[1] = dirs[1], dirs[0]
				}
				data, err := yaml.Marshal(map[string]any{"directories": dirs})
				must(t, err)
				repo := t.TempDir()
				path := filepath.Join(repo, "config.yaml")
				writeFile(t, path, data)
				var scanned, contacted atomic.Bool
				transport := Transport{Source: func(context.Context) (*sourceplugin.Client, error) {
					scanned.Store(true)
					return nil, errors.New("unexpected scan")
				}, Connect: func(context.Context, string) (*objectapi.Client, string, func() error, error) {
					client, e := objectapi.New("http://localhost")
					if e != nil {
						return nil, "", nil, e
					}
					client.HTTP = &http.Client{Transport: backupProbeTransport(func(*http.Request) (*http.Response, error) {
						contacted.Store(true)
						return nil, errors.New("unexpected storage request")
					})}
					return client, repo, func() error { return nil }, nil
				}}
				const conflict = "different encryption profile"
				for _, args := range [][]string{{"backup", tc.target}, {tc.target}} {
					err := Run(append([]string{"--config", path}, args...), "hl", func(Config) Transport { return transport }, transport.Source, "")
					if err == nil || !strings.Contains(err.Error(), conflict) {
						t.Fatalf("%v: %v", args, err)
					}
				}
				c, err := loadConfig(path)
				must(t, err)
				server := agentMCP{config: c, transport: transport}
				defer server.jobs.close()
				req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{}}
				status, err := server.backup(t.Context(), req, mcpBackupArgs{Source: tc.target, Wait: true})
				must(t, err)
				if status.Status != sessionFailed || status.Session != nil || !strings.Contains(status.Error, conflict) {
					t.Fatalf("unexpected MCP result: %+v", status)
				}
				entries, err := os.ReadDir(repo)
				must(t, err)
				if scanned.Load() || contacted.Load() || len(entries) != 1 || !bytes.Equal(readFile(t, path), data) {
					t.Fatalf("unexpected scan or writes: scan=%v storage=%v files=%v", scanned.Load(), contacted.Load(), entries)
				}
			})
		}
	}
}

func TestExplicitBackupNearestProfile(t *testing.T) {
	parent := t.TempDir()
	child := filepath.Join(parent, "child")
	file := filepath.Join(child, "file")
	writeFile(t, file, []byte("data"))
	enabled := true
	pending := &objectcrypto.Profile{Enabled: &enabled}
	dirs := []config.Source{{Path: parent}, {Path: child, Encryption: pending}}
	if _, _, err := explicitBackupSource(dirs[1:], parent, nil); err == nil {
		t.Fatal("unconfigured parent ignored pending child")
	}
	source, index, err := explicitBackupSource(dirs, file, nil)
	must(t, err)
	if index != 1 || source.Encryption != pending {
		t.Fatal("nearest pending setting lost before setup")
	}
	key, err := objectcrypto.NewProfile("test")
	must(t, err)
	copyKey := key
	dirs[1].Encryption = &key
	dirs = append(dirs, config.Source{Path: child, Encryption: &copyKey}, config.Source{Path: file, Encryption: &key})
	source, _, err = explicitBackupSource(dirs, child, nil)
	must(t, err)
	if source.Encryption == nil || source.Encryption.Fingerprint != key.Fingerprint {
		t.Fatal("matching profiles lost")
	}
}
