package integration

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCombinedMaintenanceUsesResolvedStorage(t *testing.T) {
	c := newCLI(t)
	config := filepath.Join(c.root, "config", "custom settings")
	writeFile(t, config, []byte("storage: https://ignored.invalid\n"))
	env := map[string]string{"HOBALIGHT_STORAGE": "storage"}
	writeFile(t, filepath.Join(c.source, "file.txt"), []byte("belongs to the configured repository"))
	if out, err := c.command(env, "--config", config, "backup", c.source); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	selected := filepath.Dir(config)
	configured := *c
	configured.storage = selected
	refs := configured.refs()
	if len(refs) != 1 || len(c.refs()) != 0 {
		t.Fatal("expected one session in the configured repository and none in the decoy")
	}
	for _, check := range []struct {
		args []string
		want string
	}{
		{[]string{"storage-info"}, strconv.Quote(selected)},
		{[]string{"verify", refs[0].Session}, refs[0].Session[:8]},
	} {
		out, err := c.command(env, append([]string{"--config", config}, check.args...)...)
		if err != nil || !strings.Contains(out, check.want) {
			t.Fatalf("%v: expected %q, got %v\n%s", check.args, check.want, err, out)
		}

	}
}

func TestMalformedNetworkStorageDoesNotCreateLocalRepository(t *testing.T) {
	c := newCLI(t)
	configDir := filepath.Join(c.root, "config")
	config := filepath.Join(configDir, "hobalight.conf")
	yamlFile(t, config, Config{})
	writeFile(t, filepath.Join(c.source, "file.txt"), []byte("input"))

	for _, endpoint := range []string{"./local", "https:/example.invalid/repo", "HTTP:example.invalid/repo", "ftp://example.invalid/repo", "https://example.invalid/repo?", "http://:8080"} {
		yamlFile(t, config, Config{Server: endpoint})
		out, err := c.command(nil, "--config", config, "backup", c.source)
		if err == nil || !strings.Contains(out, "invalid storage URL") {
			t.Fatalf("%q: expected invalid storage URL, got %v\n%s", endpoint, err, out)
		}
	}
	files, err := os.ReadDir(configDir)
	must(t, err)
	if len(files) != 1 || files[0].Name() != "hobalight.conf" {
		t.Fatalf("bad storage URL created files: %v", files)
	}
}

func TestCombinedGlobalFlagsBeforeMaintenance(t *testing.T) {
	c := newCLI(t)
	missing := filepath.Join(c.storage, "missing.yaml")
	for _, option := range []string{"--version", "--version=true"} {
		if out := c.ok("--config", missing, option, "storage-info"); !strings.HasPrefix(out, "hobalight ") {
			t.Fatalf("%s used the wrong executable: %s", option, out)
		}
	}
	for _, option := range []string{"--help", "--help=true"} {
		if out := c.ok("--config", missing, option, "storage-info"); !strings.Contains(out, "Storage commands: storage-info") {
			t.Fatalf("%s used the wrong help: %s", option, out)
		}
	}
	maintenanceFlags := []string{"--retention-days=30", "--retention-sessions", "2", "--trash-retention-days", "5"}
	if out := c.ok(append(maintenanceFlags, "--config", missing, "--version=true", "storage-info")...); !strings.HasPrefix(out, "hobalight ") {
		t.Fatalf("maintenance flags changed combined version: %s", out)
	}
	out := c.ok(append([]string{"--help=true", "--config", missing}, maintenanceFlags...)...)
	for _, flag := range []string{"--retention-days", "--retention-sessions", "--trash-retention-days"} {
		if !strings.Contains(out, flag) {
			t.Errorf("combined help is missing %s:\n%s", flag, out)
		}
	}
	if !strings.Contains(out, "serve") {
		t.Fatalf("combined help omitted serve:\n%s", out)
	}
	c.fails("invalid boolean value", "--version=invalid", "storage-info")
	c.fails("invalid boolean value", "--retention-days", "30", "--help=invalid", "storage-info")
	if out := c.ok("--version=true", "--version=false", "--help=false", "--", "storage-info"); !strings.Contains(out, strconv.Quote(c.storage)) {
		t.Fatalf("false flags or terminator bypassed storage-info: %s", out)
	}
	if out := c.ok("--exclude", "--version", "--help=true", "storage-info"); !strings.Contains(out, "Storage commands: storage-info") {
		t.Fatalf("flag operand consumed as an independent option: %s", out)
	}
	c.binary = storageBinary
	if out := c.ok("--version=true"); !strings.HasPrefix(out, "hobalight-storage ") {
		t.Fatalf("standalone identity changed: %s", out)
	}
}

func TestMaintenanceKeepsGlobalFlagOperands(t *testing.T) {
	c := newCLI(t)
	c.fails("flag provided but not defined", "--storage", c.storage, "storage-info")
	c.fails("invalid value", "--retention-days", "--config", "storage-info")
}

func TestMaintenanceHelpDoesNotRequireARepository(t *testing.T) {
	c := newCLI(t)
	missingConfig := filepath.Join(c.storage, "missing.yaml")
	missingStorage := filepath.Join(c.root, "missing-storage")
	commands := []struct {
		name  string
		usage []string
	}{
		{"storage-info", []string{"Show local repository settings"}},
		{"delete", []string{
			"[--force]", "Delete the entire session",
			"Remove a file or directory from that session only",
			"Remove that file object from all sessions that reference it",
		}},
		{"verify", []string{"[--repair]"}},
		{"gc", []string{"[--dry-run] [--verbose]"}},
		{"reencrypt", []string{"[--fingerprint value]"}},
	}
	for _, command := range commands {
		t.Run(command.name, func(t *testing.T) {
			combined := *c
			combined.t = t
			out := combined.ok("--config", missingConfig, command.name, "--help")
			requireOutput(t, out, "Usage: hobalight [storage options] "+command.name)
			for _, fragment := range command.usage {
				requireOutput(t, out, fragment)
			}
			standalone := *c
			standalone.t, standalone.binary = t, storageBinary
			name := command.name
			if name == "storage-info" {
				name = "info"
			}
			out = standalone.ok(name, "--help")
			requireOutput(t, out, "Usage: hobalight-storage [storage options] "+name)
			for _, fragment := range command.usage {
				requireOutput(t, out, fragment)
			}
		})
	}
	if _, err := os.Stat(missingStorage); !os.IsNotExist(err) {
		t.Fatalf("help changed the repository: %v", err)
	}
	requireOutput(t, c.ok("serve", "--help"), "serve [--listen")
	c.fails("missing.yaml", "--config", missingConfig, "delete", "--", "--help")
	c.fails("missing.yaml", "--config", missingConfig, "reencrypt", "--fingerprint", "--help")
}
