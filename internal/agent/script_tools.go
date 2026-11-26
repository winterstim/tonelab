package agent

import (
	"context"
	"encoding/json"
	"log"
	"strings"

	"github.com/winterstim/tonelab/internal/codemode"
)

// ToCodeModeDefs converts canonical agent Tool definitions to codemode.ToolDef.
func ToCodeModeDefs(defs []Tool) []codemode.ToolDef {
	out := make([]codemode.ToolDef, 0, len(defs))
	for _, d := range defs {
		effect := "reads"
		switch d.Effect {
		case Changes:
			effect = "changes"
		case Reverts:
			effect = "reverts"
		}
		out = append(out, codemode.ToolDef{
			Name:        d.Name,
			Description: d.Description,
			InputSchema: d.InputSchema,
			Effect:      effect,
			ReturnType:  d.ReturnType,
		})
	}
	return out
}

// APIDeclaration returns the TypeScript-style `daw` API declaration generated
// from MCPDefinitions.
func (t *Tools) APIDeclaration() string {
	return codemode.APIDeclaration(ToCodeModeDefs(t.MCPDefinitions()))
}

// RunScriptDefinition returns the tool definition for `run_script` with the
// generated JS API declaration embedded in its description.
func (t *Tools) RunScriptDefinition() Tool {
	return Tool{
		Name:   "run_script",
		Effect: Changes,
		Description: "Execute a JavaScript program in a sandboxed runtime using the global `daw` object to inspect and update the DAW in one turn.\n\n" +
			t.APIDeclaration(),
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"script": map[string]any{"type": "string"},
			},
			"required": []string{"script"},
		},
	}
}

// RunScript runs a JavaScript program inside the codemode sandbox against this
// Tools instance.
func (t *Tools) RunScript(ctx context.Context, args json.RawMessage) Result {
	var req struct {
		Script string `json:"script"`
	}
	if json.Unmarshal(args, &req) != nil || strings.TrimSpace(req.Script) == "" {
		return invalidArguments("script must be a non-empty string.")
	}
	ctx = context.WithValue(GroupWrites(ctx), atomicScriptKey{}, true)
	group := ctx.Value(journalKey{}).(*undoGroup)
	var failed *codemode.ToolError
	defs := ToCodeModeDefs(t.MCPDefinitions())
	invoker := t.scriptInvoker(ctx, &failed)

	scriptRes := codemode.Execute(ctx, defs, invoker, nil, req.Script, codemode.Options{})
	scriptRes.UndoGrouped = true
	scriptRes.UndoNote = ""
	if scriptRes.Error == nil {
		scriptRes.Error = failed
	}
	if scriptRes.Error == nil && ctx.Err() != nil {
		scriptRes.Error = &codemode.ToolError{Code: "stopped", Message: ctx.Err().Error()}
	}
	if scriptRes.Error != nil {
		journal := t.journalFor(ctx)
		journal.mu.Lock()
		last := len(journal.groups)
		hasWrites := last > 0 && journal.groups[last-1] == group
		journal.mu.Unlock()
		if hasWrites {
			rollback, _ := t.undoRecorded(context.WithoutCancel(ctx))
			scriptRes.Rollback = rollback.Value
		}
	}
	if err := logScript(req.Script, scriptRes); err != nil {
		log.Printf("[tonelab] script log: %v", err)
	}

	if scriptRes.Error != nil {
		return Result{
			Value: scriptRes,
			Error: &Error{Code: scriptRes.Error.Code, Message: scriptRes.Error.Message},
		}
	}
	res := Result{Value: scriptRes}
	if scriptRes.DAWCalls > 0 {
		res.UntrustedData = untrustedProjectDataNote
	}
	return res
}

func (t *Tools) scriptInvoker(ctx context.Context, failed **codemode.ToolError) codemode.Invoker {
	step := 0
	progress, _ := ctx.Value(scriptProgressKey{}).(func(int, string))

	return func(callCtx context.Context, name string, callArgs json.RawMessage) codemode.ToolResult {
		if *failed != nil {
			return codemode.ToolResult{Error: *failed}
		}
		if !t.dryRun && (name == "undo" || name == "play" || name == "stop") {
			*failed = &codemode.ToolError{Code: "not_atomic", Message: "Call this tool separately from run_script."}
			return codemode.ToolResult{Error: *failed}
		}
		if err := callCtx.Err(); err != nil {
			return codemode.ToolResult{Error: &codemode.ToolError{Code: "stopped", Message: err.Error()}}
		}
		r := t.CallMCP(callCtx, name, callArgs)
		step++
		if progress != nil {
			progress(step, name)
		}
		out := t.scriptToolResult(r)
		*failed = out.Error
		return out
	}
}

func (t *Tools) scriptToolResult(r Result) codemode.ToolResult {
	out := codemode.ToolResult{Value: r.Value}
	if r.Error != nil {
		out.Error = &codemode.ToolError{Code: r.Error.Code, Message: r.Error.Message}
	}
	if ch := changeOf(r.Value); ch != nil {
		if ch.Confirmed == nil && !t.dryRun {
			out.Error = &codemode.ToolError{Code: "unverified_write", Message: "The DAW did not confirm the write."}
		}
		out.Change = &codemode.Change{
			Track:     ch.Track,
			Param:     ch.Param,
			Requested: ch.Requested,
			Confirmed: ch.Confirmed,
			Note:      ch.Note,
		}
	}
	return out
}

type scriptProgressKey struct{}

// WithScriptProgress registers a callback for completed script steps.
func WithScriptProgress(ctx context.Context, fn func(int, string)) context.Context {
	return context.WithValue(ctx, scriptProgressKey{}, fn)
}

type atomicScriptKey struct{}
