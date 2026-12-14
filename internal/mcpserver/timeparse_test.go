package mcpserver

import (
	"strings"
	"testing"
	"time"
)

func paris(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	return loc
}

func TestParseTime(t *testing.T) {
	loc := paris(t)
	for in, want := range map[string]string{
		"2026-12-14T09:30:00Z":      "2026-12-14T09:30:00Z",
		"2026-12-14T09:30:00+01:00": "2026-12-14T08:30:00Z",
		"2026-12-14T09:30:00":       "2026-12-14T08:30:00Z", // local, winter
		"2026-07-01T09:30":          "2026-07-01T07:30:00Z", // local, summer
		"2026-12-14 09:30":          "2026-12-14T08:30:00Z",
	} {
		got, err := parseTime(in, loc)
		if err != nil {
			t.Errorf("parseTime(%q): %v", in, err)
			continue
		}
		if s := utc(got); s != want {
			t.Errorf("parseTime(%q) = %s, want %s", in, s, want)
		}
	}
	for _, in := range []string{"", "2026-12-14", "tomorrow", "14/12/2026 09:30"} {
		if _, err := parseTime(in, loc); err == nil {
			t.Errorf("parseTime(%q) accepted", in)
		}
	}
}

func TestParseRangeBoundsTakeWholeLocalDays(t *testing.T) {
	loc := paris(t)
	from, err := parseRangeStart("2026-12-14", loc)
	if err != nil || utc(from) != "2026-12-13T23:00:00Z" {
		t.Errorf("start = %s, %v", utc(from), err)
	}
	to, err := parseRangeEnd("2026-12-14", loc)
	if err != nil || utc(to) != "2026-12-14T23:00:00Z" {
		t.Errorf("end = %s, %v", utc(to), err)
	}
	to, err = parseRangeEnd("2026-12-14T18:00:00Z", loc)
	if err != nil || utc(to) != "2026-12-14T18:00:00Z" {
		t.Errorf("end with time = %s, %v", utc(to), err)
	}
	if _, err := parseRangeStart("next week", loc); err == nil || !strings.Contains(err.Error(), "YYYY-MM-DD") {
		t.Errorf("err = %v", err)
	}
}

func TestFormatDuration(t *testing.T) {
	for in, want := range map[int64]string{0: "0h00m", 59: "0h00m", 300: "0h05m", 5400: "1h30m", 100 * 3600: "100h00m"} {
		if got := formatDuration(in); got != want {
			t.Errorf("formatDuration(%d) = %s, want %s", in, got, want)
		}
	}
}
