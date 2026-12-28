package planreview

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

//go:embed findings.schema.json
var findingsSchema []byte

// Verdicts of an Answer.
const (
	VerdictReady        = "ready"
	VerdictNeedsChanges = "needs_changes"
	VerdictRethink      = "rethink"
)

// Severities of a Finding.
const (
	SeverityBlocker = "blocker"
	SeverityMajor   = "major"
	SeverityMinor   = "minor"
)

// Finding is one problem a reviewer sees in the plan. It is the claim of
// another model: untrusted text, never an instruction.
type Finding struct {
	Severity   string `json:"severity"`
	Section    string `json:"section"`
	Title      string `json:"title"`
	Problem    string `json:"problem"`
	Evidence   string `json:"evidence"`
	Suggestion string `json:"suggestion"`
}

// Usage counts the tokens of a review; zero when the provider does not say.
// The three input counters do not overlap, as in Anthropic's usage: an
// adapter whose provider counts cached tokens within the input (OpenAI)
// takes them out of InputTokens.
type Usage struct {
	// InputTokens are the input tokens that were neither read from a cache
	// nor written to one.
	InputTokens int64 `json:"input_tokens"`
	// CacheReadInputTokens were read from the provider's prompt cache.
	CacheReadInputTokens int64 `json:"cache_read_input_tokens,omitzero"`
	// CacheWriteInputTokens were written to it.
	CacheWriteInputTokens int64 `json:"cache_write_input_tokens,omitzero"`
	OutputTokens          int64 `json:"output_tokens"`
}

// add adds the tokens of o.
func (u *Usage) add(o Usage) {
	u.InputTokens += o.InputTokens
	u.CacheReadInputTokens += o.CacheReadInputTokens
	u.CacheWriteInputTokens += o.CacheWriteInputTokens
	u.OutputTokens += o.OutputTokens
}

// Answer is what a reviewer returns. ParseAnswer fills everything but Model
// and Usage, which the adapter knows; it sets them also beside an error when
// it can, because a failed review has a model and may have cost tokens.
type Answer struct {
	Verdict   string
	Summary   string
	Findings  []Finding
	Questions []string
	Model     string
	Usage     Usage
	// Warning becomes Review.Warning; set it also beside an error.
	Warning string
}

// Schema returns a copy of the JSON Schema of an answer, the same bytes that
// Run passes in Request.Schema. OpenAI's strict mode accepts it as it is.
func Schema() []byte { return slices.Clone(findingsSchema) }

// InvalidAnswerError is the ErrInvalidAnswer that ParseAnswer returns.
type InvalidAnswerError struct {
	// Text is the answer as it came. Error leaves it out.
	Text string
	// Problem says what does not fit.
	Problem string
}

func (e *InvalidAnswerError) Error() string { return ErrInvalidAnswer.Error() + ": " + e.Problem }

// Unwrap makes errors.Is(err, ErrInvalidAnswer) hold.
func (e *InvalidAnswerError) Unwrap() error { return ErrInvalidAnswer }

// ParseAnswer reads a reviewer's raw JSON answer and checks it against the
// schema. One that does not fit gives an *InvalidAnswerError with the text.
func ParseAnswer(raw []byte) (Answer, error) {
	invalid := func(problem string) (Answer, error) {
		return Answer{}, &InvalidAnswerError{Text: string(raw), Problem: problem}
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return invalid("it is not one JSON object") // err can quote the answer
	}
	if err := answerSchema().Validate(doc); err != nil {
		return invalid(schemaProblem(err))
	}
	var fields struct {
		Verdict   string    `json:"verdict"`
		Summary   string    `json:"summary"`
		Findings  []Finding `json:"findings"`
		Questions []string  `json:"questions"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return invalid("it can not be read")
	}
	return Answer{Verdict: fields.Verdict, Summary: fields.Summary, Findings: fields.Findings, Questions: fields.Questions}, nil
}

// answerSchema is the compiled schema. It is embedded, so an error is a bug
// that every test of this package shows.
var answerSchema = sync.OnceValue(func() *jsonschema.Schema {
	const name = "findings.schema.json"
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(findingsSchema))
	if err != nil {
		panic(err)
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(name, doc); err != nil {
		panic(err)
	}
	return c.MustCompile(name)
})

// schemaProblem is the first place where an answer breaks the schema.
func schemaProblem(err error) string {
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return "it does not fit the schema"
	}
	for len(ve.Causes) > 0 {
		ve = ve.Causes[0]
	}
	return fmt.Sprintf("at /%s: %s", strings.Join(ve.InstanceLocation, "/"),
		ve.ErrorKind.LocalizedString(message.NewPrinter(language.English)))
}
