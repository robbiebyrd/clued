//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
)

// usage is what the stand-in reports for each answer.
const (
	inputTokens     = 1200
	cachedTokens    = 200
	outputTokens    = 30
	reasoningTokens = 10
)

// item is one output item of the Responses API.
type item map[string]any

// text is an answer that ends the turn.
func text(s string) item {
	return item{"type": "message", "role": "assistant", "content": []any{item{"type": "output_text", "text": s}}}
}

// script is a call of Codex's `exec` tool, through which the model runs its
// other tools: the input is JavaScript.
func script(js string) item {
	return item{"type": "custom_tool_call", "name": "exec", "input": js}
}

func quoted(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err) // a string cannot fail to marshal
	}
	return string(b)
}

// shell is a script that runs a command and shows its output.
func shell(command string) item {
	return script("const r = await tools.exec_command({cmd: " + quoted(command) + "}); text(r.output);")
}

// addFile is a script that adds a file of one line with apply_patch.
func addFile(path, line string) item {
	patch := "*** Begin Patch\n*** Add File: " + path + "\n+" + line + "\n*** End Patch"
	return script("text(await tools.apply_patch(" + quoted(patch) + "));")
}

// collaboration is a call of one of Codex's subagent tools.
func collaboration(name string, args item) item {
	b, err := json.Marshal(args)
	if err != nil {
		panic(err) // strings and numbers cannot fail to marshal
	}
	return item{"type": "function_call", "namespace": "collaboration", "name": name, "arguments": string(b)}
}

// request is one request to the model. Thread differs from Session in a
// subagent.
type request struct {
	Session, Thread string
	Body            string
}

func (r request) root() bool { return r.Session == r.Thread }

// model stands in for the model: a server on 127.0.0.1 that speaks as much of
// the Responses API as Codex needs. The session's own requests get the answers
// of root one after the other, those of its subagent the answers of child, and
// a request past the end gets a text. It keeps every request.
//
// It is Codex's HTTP proxy too. It refuses each such request and keeps its
// address, so a Codex that wants to reach the internet is seen.
type model struct {
	*http.Server
	addr string

	mu          sync.Mutex
	answered    int
	root, child []item
	requests    []request
	others      []string
}

func startModel() (*model, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	m := &model{addr: ln.Addr().String()}
	m.Server = &http.Server{Handler: m}
	go func() { _ = m.Serve(ln) }()
	return m, nil
}

// script sets the answers for the next session and forgets the requests.
func (m *model) script(root, child []item) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.root, m.child, m.requests = slices.Clone(root), slices.Clone(child), nil
}

// got is the requests since the last script.
func (m *model) got() []request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.requests)
}

// otherAddresses are the requests that were not for the model.
func (m *model) otherAddresses() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.others)
}

func (m *model) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.IsAbs() || r.URL.Path != "/v1/responses" {
		m.mu.Lock()
		m.others = append(m.others, r.Method+" "+r.Host+r.URL.Path)
		m.mu.Unlock()
		http.Error(w, "only the stand-in for the model is here", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, answer := m.next(request{r.Header.Get("Session-Id"), r.Header.Get("Thread-Id"), string(body)})
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = w.Write(events(id, answer))
}

// next keeps the request and takes its answer off the list.
func (m *model) next(r request) (id string, answer item) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, r)
	m.answered++
	list := &m.root
	if !r.root() {
		list = &m.child
	}
	answer = text("There is nothing more to do.")
	if len(*list) > 0 {
		answer, *list = (*list)[0], (*list)[1:]
	}
	answer["id"] = fmt.Sprintf("item_%d", m.answered)
	if strings.HasSuffix(answer["type"].(string), "_call") {
		answer["call_id"] = fmt.Sprintf("call_%d", m.answered)
	}
	return fmt.Sprintf("resp_%d", m.answered), answer
}

// events is the stream of one answer.
func events(id string, answer item) []byte {
	var out bytes.Buffer
	for _, e := range []item{
		{"type": "response.created", "response": item{"id": id}},
		{"type": "response.output_item.done", "item": answer},
		{"type": "response.completed", "response": item{"id": id, "usage": item{
			"input_tokens": inputTokens, "input_tokens_details": item{"cached_tokens": cachedTokens},
			"output_tokens": outputTokens, "output_tokens_details": item{"reasoning_tokens": reasoningTokens},
			"total_tokens": inputTokens + outputTokens,
		}}},
	} {
		b, err := json.Marshal(e)
		if err != nil {
			panic(err) // maps of strings and numbers cannot fail to marshal
		}
		fmt.Fprintf(&out, "event: %s\ndata: %s\n\n", e["type"], b)
	}
	return out.Bytes()
}
