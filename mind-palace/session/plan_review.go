package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
)

// PlanReview is the "planReview" block of the config file: how plans are
// reviewed by other models on this machine. Only the file and the CLUED_*
// variables below set it; a repository's mind-palace.config.yaml and
// `session config-pull` can not, since either could then choose where a plan
// is sent and with whose key.
type PlanReview struct {
	// Reviewers are preselected when a review is offered; the user sees and
	// confirms them. Names are not checked here.
	Reviewers []string `json:"reviewers"`
	// Models maps a reviewer to the model it uses instead of its default.
	Models map[string]string `json:"models"`
	// TimeoutSeconds is the time limit of each reviewer;
	// DefaultPlanReviewTimeoutSeconds when unset or not positive.
	TimeoutSeconds int `json:"timeoutSeconds"`
	// Keys are the stored API keys by provider. Read one with Key, which
	// knows the provider's own variable too.
	Keys PlanReviewKeys `json:"keys"`
}

// DefaultPlanReviewTimeoutSeconds is the time limit of one reviewer.
const DefaultPlanReviewTimeoutSeconds = 300

// The variables that override the block. Reviewers is comma-separated
// (codex,gemini), models comma-separated reviewer=model pairs
// (codex=model-a,claude=model-b) that replace the file's map, and the
// timeout a positive whole number. Keys have no CLUED_* variable: see
// PlanReviewKeyEnv.
const (
	PlanReviewReviewersEnv = "CLUED_PLAN_REVIEW_REVIEWERS"
	PlanReviewModelsEnv    = "CLUED_PLAN_REVIEW_MODELS"
	PlanReviewTimeoutEnv   = "CLUED_PLAN_REVIEW_TIMEOUT_SECONDS"
)

// PlanReviewProviders are the providers that take an API key.
var PlanReviewProviders = []string{"openai", "anthropic", "gemini"}

// PlanReviewKeySourceConfig is the source Key reports for a stored key.
const PlanReviewKeySourceConfig = "config.json"

// PlanReviewKeyEnv is the provider's own API key variable, "" for an unknown
// provider.
func PlanReviewKeyEnv(provider string) string {
	switch provider {
	case "openai":
		return "OPENAI_API_KEY"
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "gemini":
		return "GEMINI_API_KEY"
	}
	return ""
}

// Key is the provider's API key and where it came from: the name of the
// provider's variable, which wins, or PlanReviewKeySourceConfig. Both are
// empty when there is no key or the provider is unknown.
func (p PlanReview) Key(provider string) (key, source string) {
	env := PlanReviewKeyEnv(provider)
	if env == "" {
		return "", ""
	}
	if v := strings.TrimSpace(os.Getenv(env)); v != "" {
		return v, env
	}
	if v := strings.TrimSpace(p.Keys[provider]); v != "" {
		return v, PlanReviewKeySourceConfig
	}
	return "", ""
}

// PlanReviewKeys holds API keys by provider. Formatting or marshalling it
// names the providers that have a key and never shows one, so the JSON is
// for output only: the config file is written by UpdateConfigFile,
// SetPlanReviewKey and RemovePlanReviewKey, never from a Config.
type PlanReviewKeys map[string]string

func (k PlanReviewKeys) stored() []string {
	out := []string{}
	for _, provider := range PlanReviewProviders {
		if k[provider] != "" {
			out = append(out, provider)
		}
	}
	return out
}

// Format implements fmt.Formatter, for every verb: a Stringer would not
// cover %d or %#v.
func (k PlanReviewKeys) Format(f fmt.State, _ rune) { fmt.Fprint(f, k.stored()) }

// MarshalJSON writes {"<provider>": true} for each stored key.
func (k PlanReviewKeys) MarshalJSON() ([]byte, error) {
	out := map[string]bool{}
	for _, provider := range k.stored() {
		out[provider] = true
	}
	return json.Marshal(out)
}

// resolved applies the variables and the defaults to the file's block.
func (p PlanReview) resolved() PlanReview {
	if v := os.Getenv(PlanReviewReviewersEnv); v != "" {
		p.Reviewers = strings.Split(v, ",")
	}
	reviewers := []string{}
	for _, name := range p.Reviewers {
		if name = strings.TrimSpace(name); name != "" {
			reviewers = append(reviewers, name)
		}
	}
	p.Reviewers = reviewers
	if models := parseModels(os.Getenv(PlanReviewModelsEnv)); len(models) > 0 {
		p.Models = models
	}
	if p.Models == nil {
		p.Models = map[string]string{}
	}
	if n, err := strconv.Atoi(os.Getenv(PlanReviewTimeoutEnv)); err == nil && n > 0 {
		p.TimeoutSeconds = n
	}
	if p.TimeoutSeconds <= 0 {
		p.TimeoutSeconds = DefaultPlanReviewTimeoutSeconds
	}
	if p.Keys == nil {
		p.Keys = PlanReviewKeys{}
	}
	return p
}

// parseModels reads reviewer=model pairs; a pair without both is skipped.
func parseModels(v string) map[string]string {
	out := map[string]string{}
	for pair := range strings.SplitSeq(v, ",") {
		name, model, _ := strings.Cut(pair, "=")
		name, model = strings.TrimSpace(name), strings.TrimSpace(model)
		if name != "" && model != "" {
			out[name] = model
		}
	}
	return out
}

// SetPlanReviewKey stores the provider's API key in the config file at path,
// as UpdateConfigFile writes it: every other key is kept, the mode is 0600,
// and a missing file is created. Space around the key is dropped.
func SetPlanReviewKey(path, provider, key string) error {
	if err := checkPlanReviewProvider(provider); err != nil {
		return err
	}
	if key = strings.TrimSpace(key); key == "" {
		return errors.New("clued: the API key is empty")
	}
	return editConfigFile(path, func(doc map[string]any) (bool, error) {
		if _, err := deletePlanReviewKey(doc, provider); err != nil {
			return false, err
		}
		block, _ := doc["planReview"].(map[string]any)
		if block == nil {
			block = map[string]any{}
			doc["planReview"] = block
		}
		keys, _ := block["keys"].(map[string]any)
		if keys == nil {
			keys = map[string]any{}
			block["keys"] = keys
		}
		keys[provider] = key
		return true, nil
	})
}

// RemovePlanReviewKey drops the provider's stored API key from the config
// file at path and reports whether there was one; without one the file is
// not written. The provider's own variable, if set, still gives a key.
func RemovePlanReviewKey(path, provider string) (removed bool, err error) {
	if err := checkPlanReviewProvider(provider); err != nil {
		return false, err
	}
	err = editConfigFile(path, func(doc map[string]any) (bool, error) {
		var err error
		removed, err = deletePlanReviewKey(doc, provider)
		return removed, err
	})
	return removed && err == nil, err
}

func checkPlanReviewProvider(provider string) error {
	if !slices.Contains(PlanReviewProviders, provider) {
		return fmt.Errorf("clued: unknown API key provider (one of %s)", strings.Join(PlanReviewProviders, ", "))
	}
	return nil
}

// deletePlanReviewKey removes the provider's key wherever LoadConfig would
// read it: encoding/json matches "planReview" and "keys" in any case. A
// value there that is not an object is an error, which does not quote it.
func deletePlanReviewKey(doc map[string]any, provider string) (bool, error) {
	found := false
	blocks, err := objectsNamed(doc, "planReview")
	if err != nil {
		return false, err
	}
	for _, block := range blocks {
		all, err := objectsNamed(block, "keys")
		if err != nil {
			return false, err
		}
		for _, keys := range all {
			if _, ok := keys[provider]; ok {
				delete(keys, provider)
				found = true
			}
		}
	}
	return found, nil
}

// objectsNamed returns doc's objects under name, in any case.
func objectsNamed(doc map[string]any, name string) ([]map[string]any, error) {
	var out []map[string]any
	for k, v := range doc {
		if v == nil || !strings.EqualFold(k, name) {
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("clued: %s in the config file is not a JSON object", name)
		}
		out = append(out, obj)
	}
	return out, nil
}
