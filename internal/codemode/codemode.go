// Package codemode executes agent-generated JavaScript inside a bounded goja
// sandbox with a typed `daw` API derived directly from canonical tool
// definitions.
package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"

	"github.com/winterstim/tonelab/internal/daw"
)

const (
	// DefaultTimeout caps one script execution.
	DefaultTimeout = 2 * time.Second
	// DefaultMaxCalls caps underlying DAW tool calls per script execution.
	DefaultMaxCalls = 200
	// DefaultMaxScriptBytes caps script source size (32 KiB).
	DefaultMaxScriptBytes = 32 * 1024

	maxAllocElements = 1 << 20
	maxResultBytes   = 256 << 10
	maxCallStack     = 256
)

// ToolDef describes one DAW tool exposed to the sandbox and API declaration.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"input_schema"`
	Effect      string         `json:"effect,omitempty"`
	ReturnType  string         `json:"return_type,omitempty"`
}

// ToolError is a structured domain or sandbox failure.
type ToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *ToolError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

// Change records one parameter modification confirmed (or noted unverified) by
// the DAW layer.
type Change struct {
	Track     int    `json:"track"`
	Param     string `json:"param"`
	Requested any    `json:"requested"`
	Confirmed any    `json:"confirmed,omitempty"`
	Note      string `json:"note,omitempty"`
}

// Step records one underlying DAW tool call made by a script.
type Step struct {
	Tool      string `json:"tool"`
	Arguments string `json:"arguments"`
	Outcome   string `json:"outcome"`
	Failed    bool   `json:"failed,omitempty"`
}

// ToolResult is returned by an Invoker for a single DAW tool call.
type ToolResult struct {
	Value  any        `json:"value,omitempty"`
	Error  *ToolError `json:"error,omitempty"`
	Change *Change    `json:"-"`
}

// Invoker executes one canonical DAW tool by name and JSON arguments.
type Invoker func(ctx context.Context, name string, args json.RawMessage) ToolResult

// Options configures sandbox resource limits.
type Options struct {
	Timeout        time.Duration
	MaxCalls       int
	MaxScriptBytes int
}

// ScriptResult summarizes one script execution, including all underlying DAW
// calls, confirmed changes, and undo-grouping metadata.
type ScriptResult struct {
	Rollback    any        `json:"rollback,omitempty"`
	Value       any        `json:"value,omitempty"`
	Steps       []Step     `json:"steps,omitempty"`
	Changes     []Change   `json:"changes,omitempty"`
	DAWCalls    int        `json:"daw_calls"`
	UndoGrouped bool       `json:"undo_grouped"`
	UndoNote    string     `json:"undo_note,omitempty"`
	Error       *ToolError `json:"error,omitempty"`
}

// Execute runs script inside a fresh, locked-down goja VM with `daw` bindings
// built dynamically from defs.
func Execute(ctx context.Context, defs []ToolDef, invoker Invoker, grouper daw.UndoGrouper, script string, opts Options) ScriptResult {
	if ctx == nil {
		ctx = context.Background()
	}
	opts = defaultOptions(opts)
	if failure := validateInvocation(script, invoker, opts.MaxScriptBytes); failure != nil {
		return ScriptResult{Error: failure}
	}

	var res ScriptResult
	if grouper != nil {
		grouper.BeginUndoGroup("run_script")
		defer grouper.EndUndoGroup()
		res.UndoGrouped = true
	} else {
		res.UndoGrouped = false
		res.UndoNote = "This DAW backend does not support undo grouping; each write created its own undo step."
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	vm := goja.New()
	vm.SetMaxCallStackSize(maxCallStack)
	var budgetExceeded atomic.Bool
	var timedOut atomic.Bool

	if err := initializeSandbox(vm, runCtx, defs, invoker, opts.MaxCalls, &budgetExceeded, &res); err != nil {
		res.Error = &ToolError{Code: "internal", Message: err.Error()}
		return res
	}

	prog, compileErr := compileScript(script)
	if compileErr != nil {
		res.Error = &ToolError{Code: "script_syntax_error", Message: compileErr.Error()}
		return res
	}

	done := make(chan struct{})
	defer close(done)
	timer := time.AfterFunc(opts.Timeout, func() {
		timedOut.Store(true)
		cancel()
		vm.Interrupt("script_timeout")
	})
	defer timer.Stop()

	go func() {
		select {
		case <-ctx.Done():
			vm.Interrupt("context_cancelled")
		case <-done:
		}
	}()

	val, runErr := vm.RunProgram(prog)
	if runErr != nil {
		res.Error = classifyRunError(runErr, &budgetExceeded, &timedOut, ctx)
		return res
	}

	if budgetExceeded.Load() || timedOut.Load() || ctx.Err() != nil {
		res.Error = classifyRunError(&goja.InterruptedError{}, &budgetExceeded, &timedOut, ctx)
		return res
	}
	res.Value, res.Error = encodeScriptValue(val)
	return res
}

func initializeSandbox(vm *goja.Runtime, ctx context.Context, defs []ToolDef, invoker Invoker, maxCalls int, budgetExceeded *atomic.Bool, res *ScriptResult) error {
	var setupErr error
	if exception := vm.Try(func() {
		setupErr = setupSandbox(vm, ctx, defs, invoker, maxCalls, budgetExceeded, res)
	}); exception != nil {
		return exception
	}
	return setupErr
}

func defaultOptions(opts Options) Options {
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.MaxCalls <= 0 {
		opts.MaxCalls = DefaultMaxCalls
	}
	if opts.MaxScriptBytes <= 0 {
		opts.MaxScriptBytes = DefaultMaxScriptBytes
	}
	return opts
}

func validateInvocation(script string, invoker Invoker, limit int) *ToolError {
	if len(script) > limit {
		return &ToolError{Code: "script_too_large", Message: fmt.Sprintf("Script exceeds %d byte limit.", limit)}
	}
	if strings.TrimSpace(script) == "" {
		return &ToolError{Code: "invalid_arguments", Message: "Script must not be empty."}
	}
	if invoker == nil {
		return &ToolError{Code: "internal", Message: "No tool invoker was provided."}
	}
	return nil
}

func encodeScriptValue(value goja.Value) (any, *ToolError) {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return nil, nil
	}
	encodedValue, err := json.Marshal(value.Export())
	if err != nil {
		return nil, &ToolError{Code: "invalid_result", Message: "Script result cannot be encoded as JSON."}
	}
	if len(encodedValue) > maxResultBytes {
		return nil, &ToolError{Code: "result_too_large", Message: "Script result exceeds the 256 KiB limit."}
	}
	var decoded any
	if err = json.Unmarshal(encodedValue, &decoded); err != nil {
		return nil, &ToolError{Code: "invalid_result", Message: err.Error()}
	}
	return decoded, nil
}

func compileScript(script string) (*goja.Program, error) {
	prog, err := goja.Compile("script.js", script, false)
	if err == nil {
		return prog, nil
	}
	// Models often write top-level `return ...;` inside a script body.
	if strings.Contains(err.Error(), "Illegal return statement") {
		wrapped := "(function(){\n" + script + "\n})()"
		if wrappedProg, wrapErr := goja.Compile("script.js", wrapped, false); wrapErr == nil {
			return wrappedProg, nil
		}
	}
	return nil, err
}

func classifyRunError(err error, budgetExceeded, timedOut *atomic.Bool, ctx context.Context) *ToolError {
	var overflow *goja.StackOverflowError
	if errors.As(err, &overflow) {
		return &ToolError{Code: "stack_limit", Message: "Script exceeded the call stack limit."}
	}

	if budgetExceeded.Load() {
		return &ToolError{Code: "call_budget_exceeded", Message: "Script exceeded the maximum allowed DAW call budget."}
	}
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		if timedOut.Load() || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &ToolError{Code: "script_timeout", Message: "Script execution exceeded the time limit."}
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return &ToolError{Code: "stopped", Message: "Stopped."}
		}
		return &ToolError{Code: "script_interrupted", Message: interrupted.String()}
	}
	var exc *goja.Exception
	if errors.As(err, &exc) {
		return classifyException(exc)
	}
	return &ToolError{Code: "script_error", Message: err.Error()}
}

func classifyException(exc *goja.Exception) *ToolError {
	fallback := &ToolError{Code: "script_error", Message: exc.Error()}
	obj, ok := exc.Value().(*goja.Object)
	if !ok {
		return fallback
	}
	code := obj.Get("code")
	if code == nil || goja.IsUndefined(code) || goja.IsNull(code) || code.String() == "" {
		return fallback
	}
	text := fallback.Message
	if message := obj.Get("message"); message != nil && !goja.IsUndefined(message) && !goja.IsNull(message) {
		text = message.String()
	}
	return &ToolError{Code: code.String(), Message: text}
}
