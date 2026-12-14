package agent

import (
	"strings"
	"testing"
	"time"
)

func TestCalendarNavigation(t *testing.T) {
	var refs []Reference
	for _, stamp := range []string{"2026/12/14/17:01:02", "2026/12/14/16:02:03", "2026/12/01/18:00:00", "2026/01/01/18:00:00", "2025/12/14/12:00:00"} {
		at, err := time.ParseInLocation("2006/01/02/15:04:05", stamp, time.Local)
		must(t, err)
		refs = append(refs, Reference{Started: at.UTC().Format(time.RFC3339Nano), Session: stamp, Comment: "note"})
	}
	for start, want := range map[string]string{"": "2026/ 2025/", "2026": "12 Dec/ 01 Jan/", "2026/12": "14/ 01/", "2026/12/14": "17:01:02 16:02:03"} {
		pages, err := browseCalendar(refs, nil, start)
		must(t, err)
		p := pages[len(pages)-1]
		p.refresh()
		var labels []string
		for _, row := range p.rows {
			label, _, _ := strings.Cut(row.label, "  ")
			labels = append(labels, label)
		}
		if strings.Join(labels, " ") != want {
			t.Fatalf("%s: %v", start, labels)
		}
	}
	pages, err := browseCalendar(refs, nil, "2026/12/14/16:02:03")
	must(t, err)
	if got := pages[3].baseRows[1].label; got != "16:02:03  note" {
		t.Fatal(got)
	}
	if len(pages) != 4 || pages[3].selected != 1 || !pages[3].day {
		t.Fatal("wrong session selected")
	}
	pages, err = browseCalendar(refs[:2], nil, "")
	must(t, err)
	if len(pages) != 4 || pages[3].title != "Sessions  2026/12/14" {
		t.Fatal("lost shared date")
	}
	for _, bad := range []string{"2025/02/29", "2027", "2026/12/14/16:02:03", "../", "2026/12/14/24:00:00"} {
		if _, err := browseCalendar(append(refs, refs[1]), nil, bad); err == nil {
			t.Errorf("accepted missing, invalid or ambiguous date %s", bad)
		}
	}
}

func TestCalendarMonthFilter(t *testing.T) {
	var refs []Reference
	for _, month := range []time.Month{time.December, time.November} {
		at := time.Date(2026, month, 1, 0, 0, 0, 0, time.Local)
		refs = append(refs, Reference{Started: at.UTC().Format(time.RFC3339)})
	}
	pages, err := browseCalendar(refs, nil, "2026/11/")
	must(t, err)
	year := pages[1]
	if year.selected != 1 || pages[2].title != "Sessions  2026/11" {
		t.Fatal("numeric month path did not select November")
	}
	for _, filter := range []string{"11", "11/", "nov"} {
		year.filter = filter
		year.refresh()
		if len(year.rows) != 1 || year.rows[0].label != "11 Nov/" || year.rows[0].calendar != pages[2] {
			t.Errorf("filter %q: got %v", filter, year.rows)
		}
	}
}
