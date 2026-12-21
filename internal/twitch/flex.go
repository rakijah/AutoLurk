package twitch

import (
	"bytes"
	"strconv"
)

// Int reads a JSON number or a string holding one. Anything else reads as 0.
type Int int64

func (n *Int) UnmarshalJSON(data []byte) error {
	data = bytes.Trim(bytes.TrimSpace(data), `"`)
	v, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil {
		*n = 0
		return nil //nolint:nilerr // non-numbers read as 0
	}
	*n = Int(v)
	return nil
}

// String formats n in decimal.
func (n Int) String() string { return strconv.FormatInt(int64(n), 10) }
