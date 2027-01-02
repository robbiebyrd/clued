package agenthook

import (
	"context"
	"strings"
)

// Permission is a listener's decision, ordered by strictness.
type Permission int

const (
	PermissionNone Permission = iota
	PermissionAllow
	PermissionAsk
	PermissionDeny
)

// Response is what a listener answers. On prompt.submitted, deny blocks the prompt.
type Response struct {
	Permission      Permission
	Reason          string
	Context         string
	KeepGoing       bool
	KeepGoingReason string
	Halt            bool
	HaltReason      string
	UserMessage     string
	// AfterReply, when set, is for what may be done only once the agent has the answer, such
	// as recording that its user was told. The dispatcher runs it after it has written the
	// reply, in what the listener left of its Timeout, and not at all when the reply was not
	// written, the run was cancelled or that time is over. It is no part of the reply.
	AfterReply func(context.Context) `json:"-"`
}

// Answer is one listener's response.
type Answer struct {
	Listener string
	Response Response
}

// Merge combines answers in order: the strictest permission wins (its reason
// from the first answer holding it), contexts join with a blank line,
// KeepGoing and Halt are ORed (reasons from the first), user messages join
// with a newline.
func Merge(answers []Answer) Response {
	var out Response
	var ctx, msgs []string
	for _, a := range answers {
		r := a.Response
		if r.Permission > out.Permission {
			out.Permission, out.Reason = r.Permission, r.Reason
		}
		if r.Context != "" {
			ctx = append(ctx, r.Context)
		}
		if r.KeepGoing && !out.KeepGoing {
			out.KeepGoing, out.KeepGoingReason = true, r.KeepGoingReason
		}
		if r.Halt && !out.Halt {
			out.Halt, out.HaltReason = true, r.HaltReason
		}
		if r.UserMessage != "" {
			msgs = append(msgs, r.UserMessage)
		}
	}
	out.Context = strings.Join(ctx, "\n\n")
	out.UserMessage = strings.Join(msgs, "\n")
	return out
}

// Cap is a set of what an agent honours on one event kind.
type Cap uint

const (
	CapDeny Cap = 1 << iota
	CapAsk
	CapAllow
	CapAddContext
	CapSystemMessage
	CapStopAgent
	CapContinueAgent
)

// Capabilities maps each kind to what the agent honours there.
type Capabilities map[Kind]Cap

// Lower removes what the agent cannot honour on kind k and returns what was
// dropped, for the log. Ask becomes deny where only deny exists (reason kept).
func (c Capabilities) Lower(k Kind, r Response) (Response, []string) {
	caps := c[k]
	var dropped []string
	switch r.Permission {
	case PermissionDeny:
		if caps&CapDeny == 0 {
			dropped = append(dropped, "deny")
			r.Permission, r.Reason = PermissionNone, ""
		}
	case PermissionAsk:
		if caps&CapAsk == 0 {
			if caps&CapDeny != 0 {
				dropped = append(dropped, "ask->deny")
				r.Permission = PermissionDeny
			} else {
				dropped = append(dropped, "ask")
				r.Permission, r.Reason = PermissionNone, ""
			}
		}
	case PermissionAllow:
		if caps&CapAllow == 0 {
			dropped = append(dropped, "allow")
			r.Permission, r.Reason = PermissionNone, ""
		}
	}
	if r.Context != "" && caps&CapAddContext == 0 {
		dropped = append(dropped, "context")
		r.Context = ""
	}
	if r.UserMessage != "" && caps&CapSystemMessage == 0 {
		dropped = append(dropped, "user message")
		r.UserMessage = ""
	}
	if r.Halt && caps&CapStopAgent == 0 {
		dropped = append(dropped, "halt")
		r.Halt, r.HaltReason = false, ""
	}
	if r.KeepGoing && caps&CapContinueAgent == 0 {
		dropped = append(dropped, "keep going")
		r.KeepGoing, r.KeepGoingReason = false, ""
	}
	return r, dropped
}
