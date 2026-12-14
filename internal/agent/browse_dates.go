package agent

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

const browseUsage = "usage: browse [--date YYYY-MM-DD] [YYYY[/MM[/DD[/HH:MM:SS]]]]"

const browseDateLayout = "2006/01/02/15:04:05"

func browseLocalTime(ref Reference) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, ref.Started)
	return at.Local()
}

func browseDatePath(ref Reference) string {
	return browseLocalTime(ref).Format(browseDateLayout)
}

// Keep the parents even when there is only one possible date. Left can
// then retrace the same path as an explicit descent through the calendar.
func browseCalendar(refs []Reference, sources map[string][]string, start string) ([]*browsePage, error) {
	root := &browsePage{calendarLevel: true, title: "Sessions", baseRows: []browseRow{}}
	groups := map[string]*browsePage{"": root}
	for _, ref := range refs {
		page := root
		at := browseLocalTime(ref)
		stamp := at.Format(browseDateLayout)
		for _, end := range []int{4, 7, 10} {
			key := stamp[:end]
			child := groups[key]
			if child == nil {
				child = &browsePage{calendarLevel: true, title: "Sessions  " + key, baseRows: []browseRow{}, day: end == 10}
				groups[key] = child
				directory := path.Base(key) + "/"
				label := directory
				if end == 7 {
					label = at.Format("01 Jan/")
				}
				page.baseRows = append(page.baseRows, browseRow{label: label, directory: directory, calendar: child})
			}
			page = child
		}
		page.baseRows = append(page.baseRows, browseRow{label: browseSessionLabel(ref), session: &ref, sources: sources[ref.Session]})
	}
	pages := []*browsePage{root}
	if start == "" {
		for page := root; len(page.baseRows) == 1 && page.baseRows[0].calendar != nil; {
			page = page.baseRows[0].calendar
			pages = append(pages, page)
		}
		return pages, nil
	}
	parts := strings.Split(strings.TrimSuffix(start, "/"), "/")
	layouts := []string{"2006", "2006/01", "2006/01/02", browseDateLayout}
	if len(parts) > len(layouts) {
		return nil, errors.New(browseUsage)
	}
	if _, err := time.Parse(layouts[len(parts)-1], strings.Join(parts, "/")); err != nil {
		return nil, errors.New(browseUsage)
	}
	for _, part := range parts {
		page := pages[len(pages)-1]
		found := false
		for i, row := range page.baseRows {
			if row.calendar != nil && row.directory == part+"/" {
				page.selected = i
				pages = append(pages, row.calendar)
				found = true
				break
			}
			if row.session != nil && strings.HasSuffix(browseDatePath(*row.session), "/"+part) {
				if found {
					return nil, fmt.Errorf("multiple sessions at %s; select one from the day", start)
				}
				page.selected = i
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("no sessions at %s", start)
		}
	}
	return pages, nil
}
