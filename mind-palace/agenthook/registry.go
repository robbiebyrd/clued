package agenthook

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"
)

// Mode is how a listener runs.
type Mode int

const (
	Sync Mode = iota
	Background
)

// Listener reacts to the events it selects.
type Listener struct {
	Name          string
	Kinds         []Kind
	ToolKinds     []ToolKind
	NativeTools   map[string][]string
	Agents        []string
	Mode          Mode
	Priority      int
	Timeout       time.Duration
	SkipNoCapture bool
	Handle        func(context.Context, *Event) (Response, error)
	// Prepare is the slow part of a sync listener's work that needs no
	// earlier listener's answer: the dispatcher starts it before the first
	// listener's Handle, within Timeout, and this listener's Handle, at its
	// turn, takes the result with Prepared. nil prepares nothing.
	Prepare func(context.Context, *Event) (any, error)
	Observe func(context.Context, *Event) error
}

// Registry holds listeners in add order. It is built, then only read: Add is
// not safe to call while another goroutine reads.
type Registry struct{ ls []Listener }

// Add validates and registers a listener.
func (r *Registry) Add(l Listener) error {
	if l.Name == "" {
		return errors.New("agenthook: listener has no name")
	}
	for _, e := range r.ls {
		if e.Name == l.Name {
			return fmt.Errorf("agenthook: duplicate listener %q", l.Name)
		}
	}
	if l.Mode != Sync && l.Mode != Background {
		return fmt.Errorf("agenthook: listener %q has unknown mode %d", l.Name, l.Mode)
	}
	if l.Mode == Sync && l.Handle == nil {
		return fmt.Errorf("agenthook: sync listener %q has no Handle", l.Name)
	}
	if l.Mode == Background && l.Observe == nil {
		return fmt.Errorf("agenthook: background listener %q has no Observe", l.Name)
	}
	if l.Timeout <= 0 {
		return fmt.Errorf("agenthook: listener %q has no timeout", l.Name)
	}
	l.Kinds = slices.Clone(l.Kinds)
	l.ToolKinds = slices.Clone(l.ToolKinds)
	l.Agents = slices.Clone(l.Agents)
	if l.NativeTools != nil {
		m := make(map[string][]string, len(l.NativeTools))
		for k, v := range l.NativeTools {
			m[k] = slices.Clone(v)
		}
		l.NativeTools = m
	}
	r.ls = append(r.ls, l)
	return nil
}

// All returns every listener in add order.
func (r *Registry) All() []Listener { return slices.Clone(r.ls) }

// Select returns the listeners of mode that match ev, by priority then add order.
func (r *Registry) Select(ev *Event, mode Mode, noCapture bool) []Listener {
	var out []Listener
	for _, l := range r.ls {
		if l.Mode != mode || (noCapture && l.SkipNoCapture) || !matches(l, ev) {
			continue
		}
		out = append(out, l)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func matches(l Listener, ev *Event) bool {
	if len(l.Agents) > 0 && !slices.Contains(l.Agents, ev.Agent) {
		return false
	}
	if len(l.Kinds) > 0 && !slices.Contains(l.Kinds, ev.Kind) {
		return false
	}
	if len(l.ToolKinds) == 0 && len(l.NativeTools) == 0 {
		return true
	}
	if ev.Tool == nil {
		return false
	}
	return slices.Contains(l.ToolKinds, ev.Tool.Kind) ||
		slices.Contains(l.NativeTools[ev.Agent], ev.Tool.Name)
}
