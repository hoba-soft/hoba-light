package agent

import (
	"testing"
	"time"
)

func TestSessionDateValidation(t *testing.T) {
	previous := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = previous })
	for _, value := range []string{"", "2024-2-01", "2023-02-29", "2024-02-30", "tomorrow"} {
		if _, err := parseSessionDate(value); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
	if _, err := parseSessionDate("2024-02-29"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		stamp, day string
		want       bool
	}{
		{"2024-02-29T00:30:00+02:00", "2024-02-28", true},
		{"2024-02-29T00:30:00+02:00", "2024-02-29", false},
		{"2024-02-29T23:59:59.999999999Z", "2024-02-29", true},
		{"2024-03-01T00:00:00Z", "2024-02-29", false},
	} {
		got, err := matchesSessionDate(tc.stamp, tc.day)
		if err != nil || got != tc.want {
			t.Fatalf("%+v: %v %v", tc, got, err)
		}
	}
	if _, _, err := sessionDateArgs([]string{"--date", "2024-02-29", "--date=2024-03-01"}); err == nil {
		t.Fatal("duplicate date accepted")
	}
}
