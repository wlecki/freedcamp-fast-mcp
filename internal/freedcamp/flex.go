package freedcamp

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// The API is loose about JSON types: the same id comes back as "123" in one
// endpoint and 123 in another, booleans show up as true, 1 or "1", and missing
// values are null or "". These types accept all of that so the structs below
// don't break when a field changes type between endpoints.

// FlexString decodes a string, number, bool or null into a string.
type FlexString string

func (s *FlexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		*s = ""
		return nil
	}
	if b[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*s = FlexString(v)
		return nil
	}
	// number or bool: keep the literal text
	*s = FlexString(string(b))
	return nil
}

// FlexInt decodes a number, numeric string, bool or null into an int64.
// Anything it can't parse becomes 0.
type FlexInt int64

func (n *FlexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	s := strings.Trim(string(b), `"`)
	switch s {
	case "", "null", "false":
		*n = 0
		return nil
	case "true":
		*n = 1
		return nil
	}
	if v, err := strconv.ParseInt(s, 10, 64); err == nil {
		*n = FlexInt(v)
		return nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		*n = FlexInt(int64(f))
		return nil
	}
	*n = 0
	return nil
}

// FlexFloat decodes a number or numeric string into a float64.
type FlexFloat float64

func (f *FlexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(bytes.TrimSpace(b)), `"`)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = FlexFloat(v)
	return nil
}

// FlexBool decodes true/false, 0/1, "0"/"1", "true"/"false" and null.
type FlexBool bool

func (v *FlexBool) UnmarshalJSON(b []byte) error {
	s := strings.ToLower(strings.Trim(string(bytes.TrimSpace(b)), `"`))
	switch s {
	case "", "null", "0", "false":
		*v = false
	default:
		*v = true
	}
	return nil
}

// FlexStrings decodes an array of ids that may be strings or numbers.
type FlexStrings []string

func (l *FlexStrings) UnmarshalJSON(b []byte) error {
	var raw []FlexString
	if err := json.Unmarshal(b, &raw); err != nil {
		// null or an object: treat as empty
		*l = nil
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		out = append(out, string(r))
	}
	*l = out
	return nil
}
