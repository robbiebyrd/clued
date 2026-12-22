// Command genagentevent copies schemas/v1/agent-event.json into the
// properties.agent_event of every schemas/v1/hook.*.json, keeping each file's
// key order and two-space indentation. Run it with `go generate ./events/`
// from mind-palace/; it is idempotent.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

// node is a JSON value that keeps the key order of its objects.
type node struct {
	obj  []member
	arr  []*node
	leaf json.RawMessage
	kind byte // 'o', 'a' or 'l'
}

type member struct {
	key string
	val *node
}

func parse(dec *json.Decoder) (*node, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch d := tok.(type) {
	case json.Delim:
		if d == '{' {
			n := &node{kind: 'o'}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := parse(dec)
				if err != nil {
					return nil, err
				}
				n.obj = append(n.obj, member{k.(string), v})
			}
			_, err := dec.Token()
			return n, err
		}
		n := &node{kind: 'a'}
		for dec.More() {
			v, err := parse(dec)
			if err != nil {
				return nil, err
			}
			n.arr = append(n.arr, v)
		}
		_, err := dec.Token()
		return n, err
	default:
		b, err := json.Marshal(tok)
		return &node{kind: 'l', leaf: b}, err
	}
}

func load(b []byte) (*node, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	return parse(dec)
}

func (n *node) set(key string, v *node) {
	for i := range n.obj {
		if n.obj[i].key == key {
			n.obj[i].val = v
			return
		}
	}
	n.obj = append(n.obj, member{key, v})
}

func (n *node) get(key string) *node {
	for _, m := range n.obj {
		if m.key == key {
			return m.val
		}
	}
	return nil
}

func (n *node) write(buf *bytes.Buffer, indent string) {
	switch n.kind {
	case 'l':
		buf.Write(n.leaf)
	case 'a':
		if len(n.arr) == 0 {
			buf.WriteString("[]")
			return
		}
		buf.WriteString("[\n")
		for i, e := range n.arr {
			buf.WriteString(indent + "  ")
			e.write(buf, indent+"  ")
			if i < len(n.arr)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "]")
	case 'o':
		if len(n.obj) == 0 {
			buf.WriteString("{}")
			return
		}
		buf.WriteString("{\n")
		for i, m := range n.obj {
			k, _ := json.Marshal(m.key)
			buf.WriteString(indent + "  " + string(k) + ": ")
			m.val.write(buf, indent+"  ")
			if i < len(n.obj)-1 {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "}")
	}
}

func main() {
	dir := filepath.Join("schemas", "v1")
	src, err := os.ReadFile(filepath.Join(dir, "agent-event.json"))
	if err != nil {
		log.Fatal(err)
	}
	ae, err := load(src)
	if err != nil {
		log.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "hook.*.json"))
	if err != nil || len(paths) == 0 {
		log.Fatalf("no hook schemas in %s (run from mind-palace/events): %v", dir, err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			log.Fatal(err)
		}
		root, err := load(b)
		if err != nil {
			log.Fatalf("%s: %v", p, err)
		}
		props := root.get("properties")
		if props == nil || props.kind != 'o' {
			log.Fatalf("%s: no properties object", p)
		}
		props.set("agent_event", ae)
		var out bytes.Buffer
		root.write(&out, "")
		out.WriteByte('\n')
		if bytes.Equal(out.Bytes(), b) {
			continue
		}
		if err := os.WriteFile(p, out.Bytes(), 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Println("updated", p)
	}
}
