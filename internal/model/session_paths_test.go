package model

import (
	"runtime"
	"strings"
	"testing"
)

func TestPortablePaths(t *testing.T) {
	for _, root := range []string{"C:/Users/person/source", "/home/person/source", "/"} {
		name := strings.TrimRight(root, "/") + "/nested/file"
		rel, err := (Session{Directory: root}).SessionPath(name)
		if err != nil || rel != "nested/file" {
			t.Fatalf("%s %s %v", root, rel, err)
		}
	}
	session := Session{Directory: "/source"}
	for _, name := range []string{"/source/../escape", "/other/file", "/source/a//b", "/source/./a", "/source/", "/source/a/.."} {
		if _, err := session.SessionPath(name); err == nil {
			t.Fatalf("accepted unsafe path: %s", name)
		}
	}
	// Names that are legal on Linux and macOS must remain listable everywhere.
	for _, name := range []string{"meeting 10:30.txt", "a\\b", "C:"} {
		rel, err := session.SessionPath("/source/" + name)
		if err != nil || rel != name {
			t.Fatalf("rejected portable name %q: %v", name, err)
		}
	}
}

func TestUserRelativeRejectsAbsoluteRoots(t *testing.T) {
	paths := []string{"/", "//", "/absolute", "/absolute/"}
	if runtime.GOOS == "windows" {
		paths = append(paths, `\`, `C:\`, `C:/`, `C:relative`, `\\server\share\`)
	}
	for _, p := range paths {
		t.Run(p, func(t *testing.T) {
			if got, err := UserRelative(p); err == nil {
				t.Fatalf("accepted absolute path %q as %q", p, got)
			}
		})
	}
	for _, tc := range []struct{ input, want string }{{"", ""}, {".", ""}, {"nested/", "nested"}, {"nested/file", "nested/file"}} {
		got, err := UserRelative(tc.input)
		if err != nil || got != tc.want {
			t.Fatalf("relative path %q: %q, %v", tc.input, got, err)
		}
	}
}

func TestUserRelativeBackslash(t *testing.T) {
	const input = `nested\file`
	want := input
	if runtime.GOOS == "windows" {
		want = "nested/file"
	}
	if got, err := UserRelative(input); err != nil || got != want {
		t.Fatalf("relative path %q: %q, %v", input, got, err)
	}
}

func TestHistoryPathForms(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"/home/me/docs/../file.txt", "/home/me/file.txt"},
		{`c:\Users\me\file.txt`, "C:/Users/me/file.txt"},
		{"C:/Users/me/file.txt", "C:/Users/me/file.txt"},
		{`\\server\share\file.txt`, "//server/share/file.txt"},
		{"/home/a\\b", "/home/a\\b"},
	} {
		got, err := HistoryPath(tc.input)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("%q: %q", tc.input, got)
		}
	}
	for _, invalid := range []string{"", "relative/file", "C:relative", "bad\x00name"} {
		if _, err := HistoryPath(invalid); err == nil {
			t.Fatal("accepted", invalid)
		}
	}
}
