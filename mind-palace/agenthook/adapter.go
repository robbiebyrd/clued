package agenthook

import "time"

// Adapter translates one agent's hook protocol to and from the neutral types.
type Adapter interface {
	Agent() string
	Decode(payload []byte, now time.Time) (*Event, error)
	Encode(ev *Event, r Response) ([]byte, error)
	NoOpinion(ev *Event) []byte
	Capabilities() Capabilities
	ContextLimit() int
	NativeEvents() []string
	KindOf(native string) Kind
	ToolNames(k ToolKind) []string
}
