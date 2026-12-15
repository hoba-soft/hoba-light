package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNativeRelativePortableNames(t *testing.T) {
	for _, name := range []string{"meeting 10:30.txt", "a\\b", "C:"} {
		_, err := nativeRelative(name)
		if (runtime.GOOS == "windows") != (err != nil) {
			t.Fatalf("native %q: %v", name, err)
		}
	}
}

func TestRestoreRejectsSymlinkParents(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	outside := filepath.Join(root, "outside")
	makeDir(t, dest)
	makeDir(t, outside)
	if err := os.Symlink(outside, filepath.Join(dest, "nested")); err != nil {
		t.Skip(err)
	}
	if err := safeParents(dest, filepath.Join(dest, "nested")); err == nil {
		t.Fatal("accepted symlink parent")
	}
}

func TestNativeRelativeRejectsUnsafePaths(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../escape", "a/../file", "/absolute", "a//file", "a/./file", "a\x00b"} {
		if _, err := nativeRelative(name); err == nil {
			t.Fatalf("accepted unsafe native path %q", name)
		}
	}
}

func TestWindowsRestorePathComponents(t *testing.T) {
	for _, name := range []string{
		"", ".", "..", "file.", "file ", "a/b", `a\b`, "a:stream", "a?", "a*", "a<", "a>", `a"`, "a|",
		"a\x00b", "a\x1fb", "a\xffb", "CON", "lPt9.tar.gz", "aUX.bin", "nul .txt", "PRN", "COM¹.LST",
		"LPT²", "com³", "CONIN$", "conout$.txt",
	} {
		if validWindowsComponent(name) {
			t.Errorf("Windows restore accepted %q", name)
		}
	}
	for _, name := range []string{
		"normal.txt", ".hidden", "inner space.txt", "leading space.txt", " plan.txt", "COM0", "COM10.txt",
		"other.CON", "LPT11", "COM⁴", "zdjęcie.txt",
	} {
		if !validWindowsComponent(name) {
			t.Errorf("Windows restore rejected %q", name)
		}
	}
}

func TestUnixNativeRelativeKeepsWindowsIncompatibleNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix path semantics")
	}
	for _, name := range []string{"dir./report ", "COM1.txt", "a\x1fb", "a:b"} {
		got, err := nativeRelative(name)
		if err != nil || got != name {
			t.Errorf("Unix restore normalized %q to %q (%v)", name, got, err)
		}
	}
}
