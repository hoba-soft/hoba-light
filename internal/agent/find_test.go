package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindScopesAndReferenceMetadata(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	for _, name := range []string{"Report.txt", "docs/deep/REPORT.pdf", "docs2/report.csv", "report-folder/other.txt", "docs/Отчёт.txt"} {
		writeFile(t, filepath.Join(source, filepath.FromSlash(name)), []byte(name))
	}
	s := newStore(t, filepath.Join(root, "store"))
	first, err := s.backup(source)
	must(t, err)
	must(t, os.Remove(filepath.Join(source, "Report.txt")))
	_, err = s.backup(source)
	must(t, err)
	for _, tc := range []struct {
		query, id, dir string
		want           int
	}{{"report", "", "", 5}, {"REPORT", first, "", 3}, {"report", first, "docs", 1}, {"ОТЧЁТ", first, "docs", 1}, {"missing", first, "", 0}, {"other", first, "", 1}} {
		matches, err := s.findFiles(tc.query, tc.id, tc.dir)
		must(t, err)
		if len(matches) != tc.want {
			t.Fatalf("%+v: got %d", tc, len(matches))
		}
	}
	if _, err = s.findFiles("report", first, "absent"); err == nil {
		t.Fatal("missing scope accepted")
	}
	if _, err = s.findFiles(" ", first, ""); err == nil {
		t.Fatal("empty query accepted")
	}
	// Valid reference listings allow search even when an F object is unavailable.
	var session Session
	must(t, s.read(first, 'S', &session))
	must(t, os.Remove(s.object(session.Files[0])))
	matches, err := s.findFiles("report", first, "")
	must(t, err)
	if len(matches) != 3 {
		t.Fatal(matches)
	}
	var out bytes.Buffer
	must(t, s.find([]string{first[:8], "docs", "report"}, &out))
	for _, want := range []string{first[:8], "docs/deep/REPORT.pdf", " B"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
	if err = s.find([]string{first, "../docs", "report"}, &out); err == nil {
		t.Fatal("invalid scope accepted")
	}
}

// docs

// session root

// Literal q and Unicode belong to the query; Esc then q closes search and quits.

func TestFindSelectedSessionIgnoresUnrelatedCorruption(t *testing.T) {
	s, selected, fileID, _ := verifyFixture(t)
	must(t, os.Remove(filepath.Join(s.cacheDir, selected+".yaml")))
	broken := strings.Repeat("0", 64) + "S"
	writeFile(t, s.object(broken), []byte("damaged session"))

	matches, err := s.findFiles("file", selected[:8], "")
	must(t, err)
	if len(matches) != 1 || matches[0].ref.Session != selected || matches[0].file.id != fileID {
		t.Fatalf("unexpected matches: %+v", matches)
	}
	if _, err = s.findFiles("file", "", ""); err == nil {
		t.Fatal("global find ignored the damaged session")
	}

	must(t, os.Remove(s.object(fileID)))
	s.sessionDate = "1900-01-01"
	matches, err = s.findFiles("file", selected, "")
	must(t, err)
	if len(matches) != 0 {
		t.Fatalf("search returned an out-of-date session: %+v", matches)
	}
}
