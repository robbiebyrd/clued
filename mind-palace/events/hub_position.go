package events

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrInvalidPosition wraps every error ParsePosition and
// Position.UnmarshalJSON return.
var ErrInvalidPosition = errors.New("events: invalid position")

// Position is a resume point: the hub's epoch and the last seq a client saw.
type Position struct {
	Epoch string `json:"epoch"`
	Seq   int64  `json:"seq"`
}

// ParsePosition reads "<epoch>:<seq>" (the SSE event id and the since
// query parameter).
func ParsePosition(s string) (Position, error) {
	i := strings.LastIndexByte(s, ':')
	if i <= 0 {
		return Position{}, fmt.Errorf("%w: %q is not <epoch>:<seq>", ErrInvalidPosition, s)
	}
	seq, err := strconv.ParseInt(s[i+1:], 10, 64)
	if err != nil || seq < 0 {
		return Position{}, fmt.Errorf("%w: bad seq in %q", ErrInvalidPosition, s)
	}
	return Position{Epoch: s[:i], Seq: seq}, nil
}

// String is "<epoch>:<seq>".
func (p Position) String() string {
	return p.Epoch + ":" + strconv.FormatInt(p.Seq, 10)
}

// UnmarshalJSON accepts "<epoch>:<seq>" or {"epoch": …, "seq": …}.
func (p *Position) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidPosition, err)
		}
		q, err := ParsePosition(s)
		if err != nil {
			return err
		}
		*p = q
		return nil
	}
	if len(b) == 0 || b[0] != '{' {
		return fmt.Errorf("%w: want a string or an object", ErrInvalidPosition)
	}
	type plain Position
	var q plain
	if err := json.Unmarshal(b, &q); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPosition, err)
	}
	if q.Epoch == "" || q.Seq < 0 {
		return fmt.Errorf("%w: epoch is required and seq must not be negative", ErrInvalidPosition)
	}
	*p = Position(q)
	return nil
}
