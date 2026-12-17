package events

import "strconv"

// Control event types: a stream sends them, they never pass through
// Publish, carry cluedseq 0 and an id "<epoch>-c<n>".
const (
	TypeStreamGap     = TypePrefix + TopicStream + ".gap"
	TypeStreamResumed = TypePrefix + TopicStream + ".resumed"
	TypeStreamRevoked = TypePrefix + TopicStream + ".revoked"
)

// Reasons of a stream.gap.
const (
	// GapOverflow: the stream's queue was full; first_seq … last_seq were
	// dropped for it.
	GapOverflow = "overflow"
	// GapTooOld: the resume position is older than the ring; oldest_seq is
	// the oldest event still held.
	GapTooOld = "too_old"
	// GapRestart: the resume position is from another epoch (the process
	// restarted).
	GapRestart = "restart"
	// GapInvalid: the resume position is ahead of the hub or negative.
	GapInvalid = "invalid"
)

// gapData is the data of stream.gap: first_seq and last_seq for an
// overflow, oldest_seq for the other reasons.
type gapData struct {
	Reason    string `json:"reason"`
	Epoch     string `json:"epoch"`
	FirstSeq  int64  `json:"first_seq,omitempty"`
	LastSeq   int64  `json:"last_seq,omitempty"`
	OldestSeq int64  `json:"oldest_seq,omitempty"`
}

// resumedData is the data of stream.resumed: the replay covered the seqs
// after From up to To.
type resumedData struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
}

// revokedData is the data of stream.revoked.
type revokedData struct {
	Project string `json:"project"`
}

// control is a control event not built yet: building (and its JSON
// encoding) happens in the pump, outside the hub's lock.
type control struct {
	typ     string
	subject string
	data    any
}

// build makes the control event and stamps it with the hub's epoch and the
// next control id.
func (h *hub) build(c control) CloudEvent {
	e, err := Build(Spec{Type: c.typ, Subject: c.subject, At: h.now(), Data: c.data})
	if err != nil {
		// The stream.* rows are in the catalogue and the data are plain
		// structs: this is a programming error.
		panic("events: build control event: " + err.Error())
	}
	e.Epoch = h.epoch
	e.ID = h.epoch + "-c" + strconv.FormatUint(h.ctl.Add(1), 10)
	return e
}
