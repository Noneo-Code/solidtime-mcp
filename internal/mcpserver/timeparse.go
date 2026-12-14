package mcpserver

import (
	"fmt"
	"strings"
	"time"
)

// apiTime is the timestamp format of the solidtime API (always UTC).
const apiTime = "2006-01-02T15:04:05Z"

// localLayouts are the accepted timestamps without offset, read in the user's
// timezone.
var localLayouts = []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02 15:04"}

// parseTime reads an RFC 3339 timestamp, or a date and time without offset in
// loc (the user's solidtime timezone).
func parseTime(s string, loc *time.Location) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, layout := range localLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time %q: use YYYY-MM-DDTHH:MM[:SS] (in the user's timezone %s) or RFC 3339 with an offset", s, loc)
}

// parseRangeStart reads the lower bound of a period: a date (YYYY-MM-DD) is
// the start of that day in loc.
func parseRangeStart(s string, loc *time.Location) (time.Time, error) {
	if d, ok := parseDate(s, loc); ok {
		return d, nil
	}
	return parseBound(s, loc)
}

// parseRangeEnd reads the upper bound of a period: a date (YYYY-MM-DD) is
// included, the bound is the start of the next day in loc.
func parseRangeEnd(s string, loc *time.Location) (time.Time, error) {
	if d, ok := parseDate(s, loc); ok {
		return d.AddDate(0, 0, 1), nil
	}
	return parseBound(s, loc)
}

func parseDate(s string, loc *time.Location) (time.Time, bool) {
	d, err := time.ParseInLocation(time.DateOnly, strings.TrimSpace(s), loc)
	return d, err == nil
}

func parseBound(s string, loc *time.Location) (time.Time, error) {
	t, err := parseTime(s, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q: use YYYY-MM-DD (a whole day in the user's timezone %s), YYYY-MM-DDTHH:MM or RFC 3339", s, loc)
	}
	return t, nil
}

// utc formats t for the API.
func utc(t time.Time) string { return t.UTC().Format(apiTime) }

// formatDuration renders seconds as hours and minutes, like 7h05m.
func formatDuration(seconds int64) string {
	m := seconds / 60
	return fmt.Sprintf("%dh%02dm", m/60, m%60)
}
