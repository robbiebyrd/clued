package events

import (
	"sort"
	"strings"
	"testing"
)

func TestCatalogSortedAndUnique(t *testing.T) {
	types := Types()
	if len(types) == 0 {
		t.Fatal("empty catalogue")
	}
	seen := map[string]bool{}
	names := make([]string, len(types))
	for i, ti := range types {
		if seen[ti.Type] {
			t.Errorf("duplicate %s", ti.Type)
		}
		seen[ti.Type] = true
		names[i] = ti.Type
		if !strings.HasPrefix(ti.Type, TypePrefix+ti.Topic+".") {
			t.Errorf("%s does not match its topic %q", ti.Type, ti.Topic)
		}
	}
	if !sort.StringsAreSorted(names) {
		t.Error("Types is not sorted by Type")
	}
	for _, typ := range []string{
		"cloud.clued.plan.created", "cloud.clued.story.deleted", "cloud.clued.template.updated",
		"cloud.clued.session.model_changed", "cloud.clued.stream.gap", "cloud.clued.stream.revoked",
	} {
		if _, ok := Lookup(typ); !ok {
			t.Errorf("missing %s", typ)
		}
	}
	if _, ok := Lookup("cloud.clued.nope"); ok {
		t.Error("Lookup found a missing type")
	}
}

func TestCatalogTopics(t *testing.T) {
	topics := Topics()
	if len(topics) != 14 || !sort.StringsAreSorted(topics) {
		t.Errorf("topics = %v", topics)
	}
}

func TestRegisterPanicsOnDuplicate(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("want a panic")
		}
	}()
	register(TypeInfo{Type: "cloud.clued.plan.created", Topic: TopicPlan})
}

func TestShort(t *testing.T) {
	if got := Short("cloud.clued.hook.pre_tool_use"); got != "hook.pre_tool_use" {
		t.Errorf("Short = %q", got)
	}
}

// Every catalogue row's topic is a topic a selector may name.
func TestCatalogTopicsAreTopics(t *testing.T) {
	topics := map[string]bool{}
	for _, tp := range Topics() {
		topics[tp] = true
	}
	for _, ti := range Types() {
		if !topics[ti.Topic] {
			t.Errorf("%s has topic %q, not in Topics()", ti.Type, ti.Topic)
		}
	}
}
