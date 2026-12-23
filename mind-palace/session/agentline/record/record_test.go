package record

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// full is a record with every field of every type set, its texts "secret",
// and an event for each payload. A canonical inside a multi has no multi of
// its own, or there would be no end to it.
func full(t *testing.T) Record {
	t.Helper()
	var r Record
	fill(reflect.ValueOf(&r).Elem(), nil)
	e := r.Events[0]
	r.Events = []Event{{Session: e.Session}, {Trajectory: e.Trajectory}, {Step: e.Step}, {Action: e.Action}, {Extension: e.Extension}}
	return r
}

func fill(v reflect.Value, within []reflect.Type) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("secret")
	case reflect.Int, reflect.Int64:
		v.SetInt(3)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Pointer:
		if slices.Contains(within, v.Type().Elem()) {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), within)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), within)
	case reflect.Map:
		v.Set(reflect.ValueOf(map[string]any{"any": "secret"}))
	case reflect.Interface:
		v.Set(reflect.ValueOf("secret"))
	case reflect.Struct:
		within = append(slices.Clone(within), v.Type())
		for i := range v.NumField() {
			fill(v.Field(i), within)
		}
	default:
		panic("the test does not know how to fill a " + v.Type().String())
	}
}

// leaves are the paths of the values in v.
func leaves(v any, path string, out *[]string) {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			leaves(e, strings.TrimPrefix(path+"/"+k, "/"), out)
		}
	case []any:
		for _, e := range v {
			leaves(e, path+"[]", out)
		}
	default:
		*out = append(*out, path)
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// TestStoredKeepsTheDesignsFields stores a record with every field set, one
// payload to an event. A field that is not on the list must stay out.
func TestStoredKeepsTheDesignsFields(t *testing.T) {
	all := full(t)
	var doc any
	if err := json.Unmarshal([]byte(jsonOf(t, all.Stored())), &doc); err != nil {
		t.Fatal(err)
	}
	var got []string
	leaves(doc, "", &got)
	slices.Sort(got)

	want := []string{"v", "agent", "native", "model", "cwd"}
	action := []string{"action_id", "name", "errored", "canonical/type", "canonical/shell_command/exit_code",
		"canonical/multi/actions[]/type", "canonical/multi/actions[]/shell_command/exit_code"}
	for _, f := range []string{
		"source", "stop_reason", "content[]/type", "content[]/action_id",
		"metrics/input_tokens", "metrics/output_tokens", "metrics/cache_read_tokens", "metrics/cache_write_tokens",
		"metrics/reasoning_tokens", "metrics/response_id",
		"extensions/" + Namespace + "/injected/role", "extensions/" + Namespace + "/injected/kinds[]",
	} {
		want = append(want, "events[]/step/"+f)
	}
	for _, f := range action {
		want = append(want, "events[]/action/"+f, "events[]/step/actions[]/"+f)
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("stored fields\n got %q\nwant %q", got, want)
	}
	if n := len(all.Stored().Events); n != 5 {
		t.Errorf("%d events stored of 5", n)
	}
	if again := jsonOf(t, all.Stored().Stored()); again != jsonOf(t, all.Stored()) {
		t.Errorf("storing twice changes the record: %s", again)
	}
}

// TestNamesInJSONAndBSON keeps the names of a record the same in a request
// and in a store, and shows that a store gives back what it was given.
func TestNamesInJSONAndBSON(t *testing.T) {
	seen := map[reflect.Type]bool{}
	var check func(reflect.Type)
	check = func(typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice:
			check(typ.Elem())
		case reflect.Struct:
			if seen[typ] {
				return
			}
			seen[typ] = true
			for i := range typ.NumField() {
				f := typ.Field(i)
				inJSON, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				inBSON, _, _ := strings.Cut(f.Tag.Get("bson"), ",")
				if inJSON == "" || inJSON != inBSON {
					t.Errorf("%s.%s is %q in JSON and %q in BSON", typ, f.Name, inJSON, inBSON)
				}
				check(f.Type)
			}
		}
	}
	check(reflect.TypeFor[Record]())

	want := full(t).Stored()
	if e := want.Events; e[2].Step == nil || e[2].Step.Metrics == nil || e[3].Action == nil || e[3].Action.Canonical == nil {
		t.Fatalf("the record to store lacks a step or an action: %s", jsonOf(t, want))
	}
	raw, err := bson.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Record
	if err := bson.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("from the store %s\nstored         %s", jsonOf(t, got), jsonOf(t, want))
	}
}

func TestShownRole(t *testing.T) {
	for name, tc := range map[string]struct {
		source   string
		injected *Injected
		want     string
	}{
		"a prompt":                  {SourceUser, nil, "user"},
		"a reply":                   {SourceAgent, nil, "assistant"},
		"the harness":               {SourceSystem, nil, "system"},
		"injected as the user":      {SourceSystem, &Injected{Role: "user"}, "user"},
		"injected as the agent":     {SourceSystem, &Injected{Role: "assistant"}, "assistant"},
		"injected without a role":   {SourceSystem, &Injected{}, "system"},
		"injected parts with kinds": {SourceSystem, &Injected{Role: "user", Kinds: []string{"environment"}}, "system"},
	} {
		s := &Step{Source: tc.source}
		if tc.injected != nil {
			s.Extensions = Extend(StepFacts{Injected: tc.injected})
		}
		if got := s.ShownRole(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestCheckedTexts(t *testing.T) {
	for name, tc := range map[string]struct {
		facts StepFacts
		want  []string
	}{
		"blocks":              {StepFacts{}, []string{"one", "two"}},
		"a plain string":      {StepFacts{StringContent: true}, nil},
		"injected by Claude":  {StepFacts{Injected: &Injected{Role: "user"}}, []string{"one", "two"}},
		"injected with kinds": {StepFacts{Injected: &Injected{Role: "user", Kinds: []string{"environment"}}}, nil},
	} {
		s := &Step{Content: []Part{TextPart("one"), {Type: PartImage}, TextPart("two")}, Extensions: Extend(tc.facts)}
		if got := s.CheckedTexts(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func TestTextOfAStep(t *testing.T) {
	s := &Step{Content: []Part{
		TextPart(" one\n"), TextPart(" "), {Type: PartReasoning, Reasoning: &Reasoning{Text: "a thought"}},
		{Type: PartData, Data: map[string]any{"text": "no text part"}}, TextPart("two"),
	}}
	if got := s.Text(); got != "one\ntwo" {
		t.Errorf("text %q", got)
	}
	s.Compaction = &Compaction{Summary: "the summary\n"}
	if got := s.Text(); got != "one\ntwo\nthe summary" {
		t.Errorf("text with a summary %q", got)
	}
	if got := (&Step{}).Text(); got != "" {
		t.Errorf("text of an empty step %q", got)
	}
}

func TestActionRules(t *testing.T) {
	a := Action{Output: []Part{TextPart(" a"), {Type: PartImage}, TextPart(""), TextPart("b\n")}}
	if got := a.OutputText(); got != " a\n\nb\n" {
		t.Errorf("output text %q, want the parts as they are", got)
	}
	for id, want := range map[string]string{"toolu_1": "toolu_1", "exec-7": "exec-7", MadeUpID(12, 3): "", "": "", "seq:x#1": "seq:x#1"} {
		if got := (&Action{ActionID: id}).NativeID(); got != want {
			t.Errorf("native id of %q is %q, want %q", id, got, want)
		}
	}
}

func TestActionAt(t *testing.T) {
	call := Part{Type: PartAction, ActionID: "a"}
	s := &Step{
		Content: []Part{call, TextPart("between"), call, {Type: PartAction, ActionID: "b"}},
		Actions: []Action{{ActionID: "a", Name: "Bash"}, {ActionID: "a", Name: "Read"}},
	}
	for i, want := range []string{"Bash", "", "Read", ""} {
		var got string
		if a := s.ActionAt(i); a != nil {
			got = a.Name
		}
		if got != want {
			t.Errorf("part %d is the call %q, want %q", i, got, want)
		}
	}
}

// TestEmptyIsNotAbsent keeps apart what a reader must: a result without
// text from a call, and a call with empty arguments from one with none.
func TestEmptyIsNotAbsent(t *testing.T) {
	for want, a := range map[string]Action{
		`{"action_id":"a","output":[]}`:    {ActionID: "a", Output: []Part{}},
		`{"action_id":"a","arguments":{}}`: {ActionID: "a", Arguments: map[string]any{}},
		`{"action_id":"a"}`:                {ActionID: "a"},
	} {
		if got := jsonOf(t, a); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if got := jsonOf(t, TextPart("")); got != `{"type":"text","text":""}` {
		t.Errorf("an empty text part is %s", got)
	}
}
