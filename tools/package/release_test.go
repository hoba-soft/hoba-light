package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReleasePublishesVersionNotes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("release publishing runs on Linux")
	}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum is required by the publishing runner")
	}
	script, err := filepath.Abs("../../packaging/release.sh")
	must(t, err)
	for _, state := range []string{"new", "draft", "published", "missing-artifact", "missing-notes", "empty-notes", "duplicate-notes"} {
		t.Run(state, func(t *testing.T) {
			root := t.TempDir()
			remote := filepath.Join(t.TempDir(), "remote.git")
			git := func(args ...string) string {
				t.Helper()
				command := exec.Command("git", args...)
				command.Dir = root
				command.Env = append(os.Environ(), "GIT_AUTHOR_NAME=hoba-soft", "GIT_AUTHOR_EMAIL=hoba.soft@proton.me", "GIT_COMMITTER_NAME=hoba-soft", "GIT_COMMITTER_EMAIL=hoba.soft@proton.me")
				output, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v: %s", args, err, output)
				}
				return strings.TrimSpace(string(output))
			}
			git("init", "--bare", remote)
			git("init", "-b", "main")
			git("remote", "add", "origin", remote)
			notes := "## 1.2.0 (2026-12-14)\n\n### Changes\n- Fix backups.\n"
			switch state {
			case "missing-notes":
				notes = ""
			case "empty-notes":
				notes = "## 1.2.0\n\n"
			case "duplicate-notes":
				notes += notes
			}
			changelog := filepath.Join(root, "CHANGELOG.md")
			must(t, os.WriteFile(changelog, []byte("## Unreleased\nFuture\n## 1.2.01\nOther\n"+notes+"## 1.1.0\nPast\n"), 0644))
			git("add", "CHANGELOG.md")
			git("commit", "-m", "release candidate")
			must(t, os.WriteFile(changelog, []byte("Uncommitted edits"), 0644))
			commit := git("rev-parse", "HEAD")
			git("push", "origin", "main")
			if state == "draft" || state == "published" {
				git("tag", "v1.2.0", commit)
				git("push", "origin", "refs/tags/v1.2.0")
			}
			bin := filepath.Join(root, "bin")
			must(t, os.Mkdir(bin, 0755))
			fake := `#!/usr/bin/env bash
set -eu
printf '%s\n' "$*" >> "$TEST_RELEASE_LOG"
if [[ "$1 $2" == 'run download' ]]; then
  while [[ "$1" != --dir ]]; do shift; done
  cp -R fixtures/. "$2/"
  exit 0
fi
if [[ "$1 $2" == 'release edit' ]]; then
  while [[ $# -gt 0 ]]; do
    if [[ "$1" == --notes-file ]]; then cat "$2" > "$TEST_RELEASE_LOG.notes"; break; fi
    shift
  done
  exit 0
fi
if [[ "$1 $2" == 'release view' ]]; then
  case "$TEST_RELEASE_STATE" in
    draft) echo true ;;
    published) echo false ;;
    *) exit 1 ;;
  esac
fi
`
			must(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(fake), 0755))
			var packages []string
			for _, system := range []string{"linux", "darwin", "windows"} {
				suffixes := []string{"tar.gz", "pkg"}
				if system == "linux" {
					suffixes = []string{"tar.gz", "deb", "rpm"}
				}
				if system == "windows" {
					suffixes = []string{"zip", "msi"}
				}
				for _, arch := range []string{"amd64", "arm64"} {
					if system == "darwin" && arch == "amd64" {
						continue
					}
					dir := filepath.Join(root, "fixtures", "hobalight-"+system+"-"+arch)
					must(t, os.MkdirAll(dir, 0755))
					for _, suffix := range suffixes {
						name := "hobalight_1.2.0_" + system + "_" + arch + "." + suffix
						must(t, os.WriteFile(filepath.Join(dir, name), []byte(name), 0644))
						packages = append(packages, name)
					}
				}
			}
			dist := filepath.Join(root, "build", "dist")
			must(t, os.MkdirAll(dist, 0755))
			must(t, os.WriteFile(filepath.Join(dist, "hobalight_old.zip"), nil, 0644))
			if state == "missing-artifact" {
				stale := filepath.Join(root, "build", "collected", "hobalight-linux-amd64")
				must(t, os.MkdirAll(stale, 0755))
				must(t, os.WriteFile(filepath.Join(stale, "hobalight_1.2.0_linux_amd64.deb"), nil, 0644))
				must(t, os.Remove(filepath.Join(root, "fixtures", "hobalight-linux-amd64", "hobalight_1.2.0_linux_amd64.deb")))
			}
			log := filepath.Join(root, "calls.log")
			command := exec.Command("bash", script)
			command.Dir = root
			command.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "RELEASE_VERSION=1.2.0", "RELEASE_COMMIT="+commit, "GITHUB_RUN_ID=42", "GITHUB_REPOSITORY=hoba-soft/hoba-light", "TEST_RELEASE_LOG="+log, "TEST_RELEASE_STATE="+state)
			output, err := command.CombinedOutput()
			if state == "published" || state == "missing-artifact" || strings.HasSuffix(state, "-notes") {
				calls, logErr := os.ReadFile(log)
				must(t, logErr)
				if err == nil || strings.Contains(string(calls), "release create") || strings.Contains(string(calls), "release upload") {
					t.Fatalf("must not publish: %v %s\n%s", err, output, calls)
				}
				if state != "published" && git("ls-remote", "--tags", "origin") != "" {
					t.Fatal("an incomplete release must not create a tag")
				}
				return
			}
			if err != nil {
				t.Fatalf("%v: %s", err, output)
			}
			if got := git("ls-remote", "--tags", "origin", "refs/tags/v1.2.0"); got != commit+"\trefs/tags/v1.2.0" {
				t.Fatalf("release has wrong remote tag: %q", got)
			}
			sums, err := os.ReadFile(filepath.Join(root, "build", "dist", "SHA256SUMS"))
			must(t, err)
			if len(strings.Fields(string(sums))) != len(packages)*2 {
				t.Fatal("checksums do not cover all packages")
			}
			calls, err := os.ReadFile(log)
			must(t, err)
			for _, name := range append(packages, "SHA256SUMS") {
				if !strings.Contains(string(calls), " build/dist/"+name+" ") {
					t.Fatalf("missing upload for %s: %s", name, calls)
				}
			}
			if strings.Contains(string(calls), "hobalight_old.zip") {
				t.Fatal("uploaded a stale package")
			}
			published, err := os.ReadFile(log + ".notes")
			must(t, err)
			if strings.TrimSpace(string(published)) != "### Changes\n- Fix backups." {
				t.Fatalf("unexpected release notes %q", published)
			}
			action := "release create"
			if state == "draft" {
				action = "release upload"
			}
			if !strings.Contains(string(calls), action+" v1.2.0") || !strings.Contains(string(calls), "release edit v1.2.0 --repo hoba-soft/hoba-light --notes-file") {
				t.Fatal(string(calls))
			}
			if !strings.Contains(string(calls), "--draft=false") {
				t.Fatal(string(calls))
			}
		})
	}
}
