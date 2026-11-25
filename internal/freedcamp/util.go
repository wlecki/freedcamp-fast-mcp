package freedcamp

import (
	"fmt"
	"strings"
	"time"
)

// Task and milestone status codes. 1 is Completed and 2 is In Progress, which
// is easy to get backwards.
var statusCodes = map[string]int{"todo": 0, "completed": 1, "in_progress": 2}

var statusLabels = map[int]string{0: "No Progress", 1: "Completed", 2: "In Progress"}

func statusLabel(code int) string {
	if s, ok := statusLabels[code]; ok {
		return s
	}
	return fmt.Sprintf("unknown (%d)", code)
}

// ValidationError is a bad argument, caught before calling the API.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// checkDate makes sure a date is a YYYY-MM-DD string. The API takes other
// formats without complaint and then wipes the date, so this is strict.
// An empty string is allowed and clears the date.
func checkDate(field, v string) error {
	if v == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return invalid("%s must be a date like 2026-12-31, got %q", field, v)
	}
	return nil
}

// tsToDate turns a unix timestamp into YYYY-MM-DD in loc. Use the account
// zone (Client.dater), not the host's.
func tsToDate(ts FlexInt, loc *time.Location) *string {
	if ts <= 0 {
		return nil
	}
	s := time.Unix(int64(ts), 0).In(loc).Format("2006-01-02")
	return &s
}

// tsToTime is for real instants (created, updated). The offset is in the
// string, so the host zone is fine here.
func tsToTime(ts FlexInt) *string {
	if ts <= 0 {
		return nil
	}
	s := time.Unix(int64(ts), 0).In(time.Local).Format(time.RFC3339)
	return &s
}

func excerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

func optString(s FlexString) *string {
	if s == "" {
		return nil
	}
	v := string(s)
	return &v
}

// userRef treats "", "0" and "-1" specially, as the API does for
// assigned_to_id: 0 is nobody, -1 is everyone.
func assignee(id FlexString) *string {
	switch id {
	case "", "0", "null":
		return nil
	}
	v := string(id)
	return &v
}
