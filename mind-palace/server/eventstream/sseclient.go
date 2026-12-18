package eventstream

import (
	"bufio"
	"io"
	"strings"
)

// maxSSELine caps one line a reader accepts: an event's data line is the
// whole CloudEvent (at most events.MaxFullBytes of data plus the envelope).
const maxSSELine = 1 << 20

// SSEFrame is one message of a text/event-stream: its event name ("message"
// when none), its id ("" when the frame has no id line) and its data lines
// joined by "\n".
type SSEFrame struct {
	Event string
	ID    string
	Data  string
}

// SSEReader reads the frames of a text/event-stream (the client side of
// SSEHandler): comment lines (": keepalive") are skipped, a frame ends at a
// blank line, and a frame with no data is not returned.
type SSEReader struct {
	sc *bufio.Scanner
}

// NewSSEReader reads frames from r.
func NewSSEReader(r io.Reader) *SSEReader {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxSSELine)
	return &SSEReader{sc: sc}
}

// Next returns the next frame; io.EOF when the stream ended between frames,
// io.ErrUnexpectedEOF when it ended inside one, or the read error.
func (s *SSEReader) Next() (SSEFrame, error) {
	var f SSEFrame
	var data []string
	open := false
	for s.sc.Scan() {
		line := s.sc.Text()
		if line == "" {
			if len(data) > 0 {
				if f.Event == "" {
					f.Event = "message"
				}
				f.Data = strings.Join(data, "\n")
				return f, nil
			}
			f, open = SSEFrame{}, false
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		open = true
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			f.Event = value
		case "id":
			f.ID = value
		case "data":
			data = append(data, value)
		}
	}
	if err := s.sc.Err(); err != nil {
		return SSEFrame{}, err
	}
	if open {
		return SSEFrame{}, io.ErrUnexpectedEOF
	}
	return SSEFrame{}, io.EOF
}
