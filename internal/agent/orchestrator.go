package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/winterstim/tonelab/internal/codemode"
)

// maxSchemaRetries bounds how often a model is asked to correct a tool call
// the endpoint refused. Set by measurement rather than taste: against a model
// that emits roughly half its calls as untyped text, two retries recovered 2
// runs in 5 and four recovered 4 in 5, while the cost of a retry is one fast
// request. Bounded all the same, because a model that cannot produce the
// format will not learn to, and the user is owed the real reason.
const maxSchemaRetries = 4

// maxRateLimitWaits bounds how many short waits one turn sits through. A
// free tier refills in fractions of a second and refuses several times in a
// row while it does, so one wait was losing turns that a few more recovered.
const maxRateLimitWaits = 5

// maxWaitForRateLimit caps how long a turn will sit waiting for a quota to
// refill. A per-minute token quota refills within the minute, and a turn
// carrying a web page asks for a good part of one, so waits near half a
// minute are the quota working; past a minute the limit is not the kind
// waiting fixes, and the user should hear about it instead.
const maxWaitForRateLimit = 60 * time.Second

// maxRemembered is how many past exchanges a turn carries. Enough for the
// follow-ups a conversation actually produces ("a bit more", "now the drums
// too"), short enough that a long session neither costs a fortune in tokens
// nor buries the current request in history.
const maxRemembered = 4

// maxSteps bounds the tool loop. A model that keeps calling tools is driving a
// live DAW, so an unbounded loop is not slow, it is destructive.
const maxSteps = 8

// requestTimeout covers a local model on a slow machine without letting an
// unreachable endpoint hang the UI indefinitely.
const requestTimeout = 120 * time.Second

const (
	// ModeTools exposes individual DAW tools to the model (default).
	ModeTools = "tools"
	// ModeCode exposes `run_script` with a typed JavaScript `daw` API.
	ModeCode = "code"
)

// Config points at any OpenAI-compatible endpoint, which is what makes a cloud
// key and a local runtime the same code path.
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Prices  map[string]Price

	// Mode selects "tools" (default) or "code" (sandboxed JS via run_script).
	Mode string

	// PromptPrefix allows evaluation runs to vary the cacheable prefix.
	PromptPrefix string

	// MaxUnnamedTracks caps how many distinct unnamed tracks a single turn may
	// mutate before stopping to ask the user. Zero or negative defaults to
	// DefaultMaxUnnamedTracks.
	MaxUnnamedTracks int

	// Timeout is how long one request may take. Configurable because a local
	// model on a busy machine is far slower than a remote one, and because a
	// test cannot spend the default waiting.
	Timeout time.Duration
}

// Response is what the UI receives. Domain failures arrive as Error rather
// than a Go error, matching the boundary the UI contract defines.
type Response struct {
	ModelMessages []string `json:"-"`
	Message       string
	Error         *Error

	// Changed is what the turn did to the DAW, for a UI that shows more than
	// the model's own account of it. Nil when nothing was changed, including
	// when the model only answered a question.
	Changed []Change

	// Steps is what the turn actually did, tool by tool. Recorded for the
	// user rather than for debugging: an agent that changes someone's project
	// has to be answerable for what it did, and the model's own summary is
	// the one account that cannot be checked.
	Steps []Step

	// DAWCalls is the number of underlying DAW operations executed during the
	// turn (1 per DAW tool call in tools mode, or ScriptResult.DAWCalls in code
	// mode).
	DAWCalls int

	// Tokens is what the turn cost, as the endpoint reported it.
	Tokens           Tokens
	Cost             float64
	CostKnown        bool
	SessionCost      float64
	SessionCostKnown bool

	// Plan is what a preview turn would have done, in the form it would have
	// done it. Kept executable rather than described, because re-asking a
	// model to carry out what it just proposed can produce something else,
	// and the user would have approved the first while getting the second.
	Plan []PlannedCall
}

// Step is one tool call and its outcome, as it happened.
type Step struct {
	MCPCallTime *time.Time `json:"mcp_call_time,omitempty"`
	MCPScriptID string     `json:"mcp_script_id,omitempty"`
	Tool        string
	Arguments   string
	Outcome     string
	DAWCalls    int

	// Failed marks a step the tools refused, which is worth seeing: a turn
	// that succeeded after three refusals looks different from one that did
	// not, and only the log shows it.
	Failed bool
}

// PlannedCall is one tool call held for later execution, exactly as the model
// produced it.
type PlannedCall struct {
	Tool      string
	Arguments string

	// Description is the tool's own account of what this would do, for
	// showing a user who is deciding rather than reading JSON.
	Description string
}

// Change is one parameter a turn altered, as the DAW reported it afterwards.
type Change struct {
	Track     int
	Param     string
	Requested any
	Confirmed any
	Note      string
}

// changeOf reads what a changing tool reported, if it changed anything. An
// effect parameter is named by its effect as well, since "Mix" alone says
// nothing to someone with three plugins on the track.
func changeOf(value any) *Change {
	switch applied := value.(type) {
	case Applied:
		return &Change{Track: applied.Track, Param: applied.Param, Requested: applied.Requested, Confirmed: applied.Confirmed, Note: applied.Note}
	case AppliedFX:
		change := &Change{Track: applied.Track, Param: applied.FXName + " / " + applied.Name, Requested: applied.Requested, Note: applied.Note}
		if applied.Confirmed != nil {
			change.Confirmed = *applied.Confirmed
		}
		return change
	}
	return nil
}

// Orchestrator runs the tool-calling loop: send the conversation, execute what
// the model asks for, feed the result back, repeat until it answers in prose.
type Orchestrator struct {
	config Config
	tools  *Tools
	http   *http.Client

	// What was said before. A chat interface invites follow-ups, and without
	// this they fail in a way that reads as the agent being stupid rather
	// than as the product having no memory.
	mu      sync.Mutex
	history []message
	costs   *costLedger
}

// NewOrchestrator creates a conversation with its own history and cost tracking.
func NewOrchestrator(config Config, tools *Tools) *Orchestrator {
	timeout := config.Timeout
	if timeout == 0 {
		timeout = requestTimeout
	}
	return &Orchestrator{
		config: config,
		tools:  tools,
		http:   &http.Client{Timeout: timeout},
		costs:  &costLedger{known: true},
	}
}

// Send runs one user command to completion.
func (o *Orchestrator) Send(text string) Response {
	return o.SendContext(context.Background(), text)
}

// SendContext is Send with a way out. A turn against a local model can take
// most of a minute, and a user who has changed their mind should not have to
// watch it finish; commands already sent to the DAW stay sent, which is what
// undo is for.
func (o *Orchestrator) SendContext(ctx context.Context, text string) (response Response) {
	var modelMessages []string
	defer func() { response.ModelMessages = modelMessages }()

	var tokens Tokens
	model := o.settings()
	defer func() { o.recordTurnCost(&response, model, tokens) }()
	ctx, turnSpan := startInvokeAgentSpan(ctx, model.Model)
	defer turnSpan.End()
	o.tools.BeginTurn()
	ctx = GroupWrites(ctx)
	ctx = withUnnamedTrackGuard(ctx, model.maxUnnamedTracks())
	conversation := append([]message{{Role: "system", Content: o.settings().PromptPrefix + o.prompt()}}, o.remembered()...)
	conversation = append(conversation, message{Role: "user", Content: text})

	waits := 0

	rejections := 0
	var progress Response

	for step := 0; step < maxSteps; step++ {
		if cancelled(ctx) {
			return stopped(progress.Changed, progress.Steps, progress.DAWCalls)
		}

		reply, failure := o.complete(ctx, conversation, &tokens)
		if failure != nil {
			if retryCompletion(failure, &waits, &rejections, &conversation) {
				continue
			}
			return Response{Error: failure}
		}
		modelMessages = append(modelMessages, reply.Content)
		if len(reply.ToolCalls) == 0 {
			// Only the exchange is kept, not the tool traffic: what a
			// follow-up needs is which track was meant, and replaying every
			// call would spend the context on detail the model already used.
			o.remember(text, reply.Content)
			log.Printf("[agent] turn tokens prompt=%d cached=%d completion=%d calls=%d daw_calls=%d", tokens.Prompt, tokens.Cached, tokens.Completion, tokens.Calls, progress.DAWCalls)
			progress.Message = reply.Content
			return progress
		}

		var interrupted bool
		conversation, interrupted = o.executeCalls(ctx, conversation, reply, &progress)
		if interrupted {
			return stopped(progress.Changed, progress.Steps, progress.DAWCalls)
		}
	}

	// Reached only by a model that will not stop calling tools. Ending the
	// turn is safer than continuing to command a live DAW.
	return Response{Error: &Error{
		Code:    "step_limit_reached",
		Message: "The assistant kept calling tools without finishing. Try a simpler command.",
	}}
}

func (o *Orchestrator) recordTurnCost(response *Response, model Config, tokens Tokens) {
	response.Tokens = tokens
	response.Cost, response.CostKnown = tokens.Cost(model.Prices, model.Model)
	o.costs.mu.Lock()
	if response.CostKnown {
		o.costs.total += response.Cost
	} else if tokens.Calls > 0 {
		o.costs.known = false
	}
	response.SessionCost, response.SessionCostKnown = o.costs.total, o.costs.known
	if tokens.Calls > 0 {
		log.Printf("[agent] cost turn=%g known=%t session=%g session_known=%t", response.Cost, response.CostKnown, response.SessionCost, response.SessionCostKnown)
	}
	o.costs.mu.Unlock()
}

func retryCompletion(failure *Error, waits, rejections *int, conversation *[]message) bool {
	switch failure.Code {
	case "llm_rate_limited":
		if *waits >= maxRateLimitWaits {
			return false
		}
		pause, ok := retryAfter(failure.Message)
		if !ok {
			return false
		}
		*waits++
		time.Sleep(pause)
		return true
	case "llm_tool_call_invalid":
		if *rejections >= maxSchemaRetries {
			return false
		}
		*rejections++
		*conversation = append(*conversation, message{Role: "user", Content: correctionFor(failure.Message)})
		return true
	}
	return false
}

// execute runs one tool call and phrases the outcome as a tool message. A
// failure is reported to the model rather than ending the turn, because the
// codes exist precisely so it can choose a different move.
func (o *Orchestrator) execute(ctx context.Context, call toolCall) (message, []Change, *PlannedCall, int) {
	result := o.callTool(ctx, call.Function.Name, json.RawMessage(call.Function.Arguments))

	body, err := json.Marshal(result)
	if err != nil {
		body = []byte(`{"error":{"code":"internal","message":"the tool result could not be encoded"}}`)
	}
	log.Printf("[agent] tool %s -> %s", call.Function.Name, body)

	// A change is reported to the UI from what the tool confirmed, not from
	// the model's summary, so a display cannot show something the DAW never
	// did.
	var changes []Change
	var planned *PlannedCall
	dawCalls := dawCallCount(call.Function.Name)

	if call.Function.Name == "run_script" {
		changes, planned, dawCalls = describeScriptResult(result, o.tools.dryRun)
	} else {
		if ch := changeOf(result.Value); ch != nil {
			changes = append(changes, *ch)
		}
		if proposal, ok := result.Value.(Planned); ok {
			planned = &PlannedCall{Description: proposal.Description}
		}
	}

	return message{Role: "tool", ToolCallID: call.ID, Content: string(body)}, changes, planned, dawCalls
}

func describeScriptResult(result Result, dryRun bool) (changes []Change, planned *PlannedCall, dawCalls int) {
	if sr, ok := result.Value.(codemode.ScriptResult); ok {
		dawCalls = sr.DAWCalls
		for _, ch := range sr.Changes {
			changes = append(changes, Change{
				Track:     ch.Track,
				Param:     ch.Param,
				Requested: ch.Requested,
				Confirmed: ch.Confirmed,
				Note:      ch.Note,
			})
		}
		if dryRun && sr.Error == nil && sr.DAWCalls > 0 {
			planned = &PlannedCall{Description: fmt.Sprintf("run script (%d DAW calls)", sr.DAWCalls)}
		}
	}
	return changes, planned, dawCalls
}

func dawCallCount(toolName string) int {
	switch toolName {
	case "search", "fetch_page", "run_script":
		return 0
	default:
		return 1
	}
}

// complete performs one request and returns the assistant's reply.
// remembered returns the exchanges to carry into this turn.
func (o *Orchestrator) remembered() []message {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]message(nil), o.history...)
}

// remember keeps the exchange, trimming the oldest.
func (o *Orchestrator) remember(question, answer string) {
	if answer == "" {
		return
	}

	o.mu.Lock()
	defer o.mu.Unlock()

	o.history = append(o.history,
		message{Role: "user", Content: question},
		message{Role: "assistant", Content: answer})

	if len(o.history) > maxRemembered*2 {
		o.history = o.history[len(o.history)-maxRemembered*2:]
	}
}

// Reconfigure points the agent at a different endpoint or model without a
// restart, since a user correcting a typo in a key should not have to relaunch
// the app to find out whether it was the typo.
func (o *Orchestrator) Reconfigure(config Config) {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.config = config
	if config.Timeout > 0 {
		o.http.Timeout = config.Timeout
	}
}

// settings reads the current configuration, which Reconfigure may change from
// another goroutine while a turn is running.
func (o *Orchestrator) settings() Config {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.config
}

// Exchange is one question and its answer, which is all a later turn needs of
// an earlier one.
type Exchange struct {
	Question string
	Answer   string
}

// Recall returns what the agent remembers, so a caller holding several
// conversations can put this one away and bring it back.
func (o *Orchestrator) Recall() []Exchange {
	o.mu.Lock()
	defer o.mu.Unlock()

	exchanges := make([]Exchange, 0, len(o.history)/2)
	for i := 0; i+1 < len(o.history); i += 2 {
		exchanges = append(exchanges, Exchange{
			Question: o.history[i].Content,
			Answer:   o.history[i+1].Content,
		})
	}
	return exchanges
}

// Restore replaces what the agent remembers, which is how switching
// conversations stops the new one inheriting the last one's subject.
func (o *Orchestrator) Restore(exchanges []Exchange) {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.history = nil
	for _, exchange := range exchanges {
		o.history = append(o.history,
			message{Role: "user", Content: exchange.Question},
			message{Role: "assistant", Content: exchange.Answer})
	}
	if len(o.history) > maxRemembered*2 {
		o.history = o.history[len(o.history)-maxRemembered*2:]
	}
}

// Forget drops the conversation. Offered because a user starting a new idea
// should not have to fight the last one, and because a wrong turn left in
// context keeps being wrong.
func (o *Orchestrator) Forget() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.history = nil
}

// cancelled reports whether the caller has given up.
func cancelled(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return true
	default:
		return false
	}
}

// stopped reports a turn the user ended, with what it had already done. The
// changes are real and stay, so hiding them would leave a project altered in
// ways nothing mentioned.
func stopped(changed []Change, steps []Step, dawCalls int) Response {
	return Response{
		Message:  "Stopped.",
		Changed:  changed,
		Steps:    steps,
		DAWCalls: dawCalls,
	}
}

// describe records a step from the tool message that was sent to the model,
// so the log shows what the model was told rather than a separate account of
// it that could drift.
func describe(call toolCall, result message) Step {
	step := Step{
		Tool:      call.Function.Name,
		Arguments: call.Function.Arguments,
		Outcome:   result.Content,
	}
	step.Failed = strings.Contains(result.Content, `"error"`)
	return step
}

// Apply carries out a plan a preview produced, without consulting the model
// again. That is the point of holding it: a model asked twice can answer
// differently, and the user approved the first answer.
func (o *Orchestrator) Apply(plan []PlannedCall) Response {
	ctx, span := startInvokeAgentSpan(GroupWrites(context.Background()), o.settings().Model)
	ctx = withUnnamedTrackGuard(ctx, o.settings().maxUnnamedTracks())
	defer span.End()
	var changed []Change

	var steps []Step
	dawCalls := 0

	for _, call := range plan {
		result := o.callTool(ctx, call.Tool, json.RawMessage(call.Arguments))

		body, err := json.Marshal(result)
		if err != nil {
			body = []byte(`{"error":{"code":"internal","message":"the tool result could not be encoded"}}`)
		}
		stepDAWCalls := dawCallCount(call.Tool)
		if call.Tool == "run_script" {
			if sr, ok := result.Value.(codemode.ScriptResult); ok {
				stepDAWCalls = sr.DAWCalls
				for _, ch := range sr.Changes {
					changed = append(changed, Change{
						Track:     ch.Track,
						Param:     ch.Param,
						Requested: ch.Requested,
						Confirmed: ch.Confirmed,
						Note:      ch.Note,
					})
				}
			}
		} else if change := changeOf(result.Value); change != nil {
			changed = append(changed, *change)
		}
		dawCalls += stepDAWCalls
		steps = append(steps, Step{
			Tool:      call.Tool,
			Arguments: call.Arguments,
			Outcome:   string(body),
			DAWCalls:  stepDAWCalls,
			Failed:    result.Error != nil,
		})

		if result.Error != nil {
			// Reported rather than continued: the rest of a plan may depend
			// on the step that failed, and guessing which is worse than
			// stopping.
			return Response{
				Changed:  changed,
				Steps:    steps,
				DAWCalls: dawCalls,
				Error:    &Error{Code: result.Error.Code, Message: result.Error.Message},
			}
		}
	}
	return Response{Message: "Applied.", Changed: changed, Steps: steps, DAWCalls: dawCalls}
}

// ShareCosts includes both live and preview turns in the same session total.
func (o *Orchestrator) ShareCosts(other *Orchestrator) { o.costs = other.costs }

// Undo takes back the last change Tonelab recorded, through the same journal
// the agent and the MCP server use. It is the path for an undo button, which
// must not fall back to the DAW's own history when Tonelab has a record.
func (o *Orchestrator) Undo(ctx context.Context) Result {
	if o.tools == nil {
		return failure("not_supported", "No DAW is connected.")
	}
	return o.tools.undo(ctx)
}
