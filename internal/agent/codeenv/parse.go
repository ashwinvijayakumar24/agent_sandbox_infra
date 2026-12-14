package codeenv

import (
	"regexp"
	"strconv"
	"strings"
)

// The action tags. Generation stops at either, keeping the tag in the output.
const (
	RunTag    = "<run_tests/>"
	SubmitTag = "<submit/>"
)

// StopTags is STOP_TAGS, in the RL repo's order.
var StopTags = []string{RunTag, SubmitTag}

// FormatPenalty is subtracted from the reward when any action was malformed.
const FormatPenalty = 0.1

// systemPrompt is SYSTEM_PROMPT before str.format fills {max_tool_calls}.
const systemPrompt = "You are solving a Python programming problem.\n" +
	"In each reply, write your complete solution in one ```python code block, then end " +
	"the reply with exactly one action tag:\n" +
	"  " + RunTag + "  run the public tests on that code and see the results " +
	"(at most {max_tool_calls} times), or\n" +
	"  " + SubmitTag + "  submit that code for final grading on hidden tests.\n" +
	"If you write " + SubmitTag + " without a code block, your most recent code is submitted."

// SingleTurnSystemPrompt is used when max_tool_calls is 0.
const SingleTurnSystemPrompt = "You are solving a Python programming problem.\n" +
	"Write your complete solution in one ```python code block, then end the reply with " +
	"exactly this action tag:\n  " + SubmitTag + "  submit that code for final grading on hidden tests.\n" +
	"You get one reply; there is no chance to run tests first."

// Message is one chat turn.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// MakePrompt is make_prompt: the system prompt and the problem statement with
// its public tests.
func MakePrompt(p Problem, maxToolCalls int) []Message {
	ex := make([]string, len(p.PublicTests))
	for i, t := range p.PublicTests {
		ex[i] = t.AsAssert()
	}
	user := pyStrip(p.Statement) + "\n\nYour function must be named `" + p.EntryPoint + "`." +
		"\n\nPublic tests:\n```python\n" + strings.Join(ex, "\n") + "\n```"
	sys := SingleTurnSystemPrompt
	if maxToolCalls > 0 {
		sys = strings.Replace(systemPrompt, "{max_tool_calls}", strconv.Itoa(maxToolCalls), 1)
	}
	return []Message{{Role: "system", Content: sys}, {Role: "user", Content: user}}
}

// ActionKind is what a model turn asked for.
type ActionKind string

// The action kinds.
const (
	ActRunTests ActionKind = "run_tests"
	ActSubmit   ActionKind = "submit"
	ActInvalid  ActionKind = "invalid"
)

// Action is parse_action's result. Code is nil when no block was found.
type Action struct {
	Kind  ActionKind `json:"kind"`
	Code  *string    `json:"code"`
	Error string     `json:"error"`
}

var (
	fenceRe     = regexp.MustCompile("(?is)```[ \\t]*(?:python3?|py)?[ \\t]*\\n(.*?)```")
	openFenceRe = regexp.MustCompile("(?i)```[ \\t]*(?:python3?|py)?[ \\t]*\\n")
)

// ParseAction is parse_action: the first action tag decides the action, and
// the code comes from the fenced blocks before it.
func ParseAction(text, entryPoint string) Action {
	pos, tag := -1, ""
	for _, t := range StopTags {
		if i := strings.Index(text, t); i >= 0 && (pos < 0 || i < pos) {
			pos, tag = i, t
		}
	}
	if pos < 0 {
		return Action{Kind: ActInvalid, Code: pickBlock(text, entryPoint),
			Error: "no action tag; end your reply with " + RunTag + " or " + SubmitTag}
	}
	kind := ActSubmit
	if tag == RunTag {
		kind = ActRunTests
	}
	return Action{Kind: kind, Code: pickBlock(text[:pos], entryPoint)}
}

// blocks is _blocks: closed fenced blocks, plus a final block left open
// (a model that writes the tag inside its block never closes the fence).
func blocks(text string) []string {
	ms := fenceRe.FindAllStringSubmatchIndex(text, -1)
	out := make([]string, 0, len(ms)+1)
	for _, m := range ms {
		out = append(out, text[m[2]:m[3]])
	}
	rest := text
	if len(ms) > 0 {
		rest = text[ms[len(ms)-1][1]:]
	}
	if o := openFenceRe.FindStringIndex(rest); o != nil {
		out = append(out, rest[o[1]:])
	}
	for i, b := range out {
		out[i] = pyStripChars(b, "\n")
	}
	return out
}

// pickBlock is _pick_block: the last block that defines the entry point,
// else the last non-empty block.
func pickBlock(text, entryPoint string) *string {
	var bs []string
	for _, b := range blocks(text) {
		if pyStrip(b) != "" {
			bs = append(bs, b)
		}
	}
	if len(bs) == 0 {
		return nil
	}
	if entryPoint != "" {
		pat := regexp.MustCompile(`(?m)^` + pySpaceClass + `*(?:async` + pySpaceClass + `+)?def` + pySpaceClass + `+` +
			regexp.QuoteMeta(entryPoint) + pySpaceClass + `*\(`)
		for i := len(bs) - 1; i >= 0; i-- {
			if pat.MatchString(bs[i]) {
				return &bs[i]
			}
		}
	}
	return &bs[len(bs)-1]
}
