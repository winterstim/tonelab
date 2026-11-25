// Package codemode executes agent-generated JavaScript inside a bounded goja
// sandbox with a typed `daw` API derived directly from canonical tool
// definitions.
package codemode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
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

// MethodName converts a snake_case tool name into the camelCase JS method name
// exposed on the global `daw` object.
func MethodName(toolName string) string {
	parts := strings.Split(toolName, "_")
	if len(parts) == 0 {
		return toolName
	}
	var b strings.Builder
	b.WriteString(parts[0])
	for _, part := range parts[1:] {
		if part == "" {
			continue
		}
		b.WriteString(strings.ToUpper(part[:1]))
		b.WriteString(part[1:])
	}
	return b.String()
}

// APIDeclaration generates TypeScript-style declarations for the `daw` global
// directly from the canonical tool definitions.
func APIDeclaration(defs []ToolDef) string {
	var b strings.Builder
	b.WriteString("// Global `daw` object. Each method accepts an args object or positional arguments.\n")
	b.WriteString("declare const daw: {\n")
	for _, def := range defs {
		if def.Description != "" {
			b.WriteString("  // ")
			b.WriteString(strings.ReplaceAll(def.Description, "\n", " "))
			b.WriteByte('\n')
		}
		method := MethodName(def.Name)
		order := schemaParamOrder(def.InputSchema)
		reqSet := requiredSet(def.InputSchema)
		props, _ := def.InputSchema["properties"].(map[string]any)

		retType := def.ReturnType
		if retType == "" {
			retType = "any"
		}

		if len(order) == 0 {
			fmt.Fprintf(&b, "  %s(): %s;\n", method, retType)
			continue
		}

		fields := make([]string, 0, len(order))
		for _, key := range order {
			opt := "?"
			if reqSet[key] {
				opt = ""
			}
			fields = append(fields, fmt.Sprintf("%s%s: %s", key, opt, tsType(props[key])))
		}
		fmt.Fprintf(&b, "  %s(args: { %s }): %s;\n", method, strings.Join(fields, "; "), retType)
	}
	b.WriteString("};")
	return b.String()
}

func requiredSet(schema map[string]any) map[string]bool {
	set := map[string]bool{}
	switch req := schema["required"].(type) {
	case []string:
		for _, k := range req {
			set[k] = true
		}
	case []any:
		for _, item := range req {
			if s, ok := item.(string); ok {
				set[s] = true
			}
		}
	}
	return set
}

func schemaParamOrder(schema map[string]any) []string {
	props, _ := schema["properties"].(map[string]any)
	if len(props) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var order []string
	addIfProp := func(k string) {
		if _, ok := props[k]; ok && !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	addRequired := func(req any) {
		switch req := req.(type) {
		case []string:
			for _, k := range req {
				addIfProp(k)
			}
		case []any:
			for _, item := range req {
				if s, ok := item.(string); ok {
					addIfProp(s)
				}
			}
		}
	}
	addRequired(schema["required"])
	// Keep oneOf alternatives in declared order (e.g. value before db/percent)
	// so positional JS calls keep value in its canonical position.
	switch oneOf := schema["oneOf"].(type) {
	case []map[string]any:
		for _, alt := range oneOf {
			addRequired(alt["required"])
		}
	case []any:
		for _, item := range oneOf {
			if alt, ok := item.(map[string]any); ok {
				addRequired(alt["required"])
			}
		}
	}
	var rest []string
	for k := range props {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(order, rest...)
}

func tsType(prop any) string {
	m, ok := prop.(map[string]any)
	if !ok {
		return "any"
	}
	switch enum := m["enum"].(type) {
	case []string:
		if len(enum) > 0 {
			quoted := make([]string, len(enum))
			for i, v := range enum {
				quoted[i] = fmt.Sprintf("%q", v)
			}
			return strings.Join(quoted, " | ")
		}
	case []any:
		if len(enum) > 0 {
			quoted := make([]string, 0, len(enum))
			for _, v := range enum {
				quoted = append(quoted, fmt.Sprintf("%q", fmt.Sprint(v)))
			}
			return strings.Join(quoted, " | ")
		}
	}
	switch t := m["type"].(type) {
	case string:
		return primitiveTSType(t)
	case []string:
		parts := make([]string, len(t))
		for i, one := range t {
			parts[i] = primitiveTSType(one)
		}
		return strings.Join(parts, " | ")
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				parts = append(parts, primitiveTSType(s))
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " | ")
		}
	}
	return "any"
}

func primitiveTSType(t string) string {
	switch t {
	case "integer", "number":
		return "number"
	case "string":
		return "string"
	case "boolean":
		return "boolean"
	case "array":
		return "any[]"
	case "object":
		return "Record<string, any>"
	default:
		return "any"
	}
}

// Execute runs script inside a fresh, locked-down goja VM with `daw` bindings
// built dynamically from defs.
func Execute(ctx context.Context, defs []ToolDef, invoker Invoker, grouper daw.UndoGrouper, script string, opts Options) ScriptResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTimeout
	}
	if opts.MaxCalls <= 0 {
		opts.MaxCalls = DefaultMaxCalls
	}
	if opts.MaxScriptBytes <= 0 {
		opts.MaxScriptBytes = DefaultMaxScriptBytes
	}

	var res ScriptResult
	if len(script) > opts.MaxScriptBytes {
		res.Error = &ToolError{Code: "script_too_large", Message: fmt.Sprintf("Script exceeds %d byte limit.", opts.MaxScriptBytes)}
		return res
	}
	if strings.TrimSpace(script) == "" {
		res.Error = &ToolError{Code: "invalid_arguments", Message: "Script must not be empty."}
		return res
	}
	if invoker == nil {
		res.Error = &ToolError{Code: "internal", Message: "No tool invoker was provided."}
		return res
	}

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
	var budgetExceeded atomic.Bool
	var timedOut atomic.Bool

	if err := setupSandbox(vm, runCtx, defs, invoker, opts.MaxCalls, &budgetExceeded, &res); err != nil {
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
		res.Error = classifyRunError(vm, runErr, &budgetExceeded, &timedOut, ctx)
		return res
	}

	if budgetExceeded.Load() || timedOut.Load() || ctx.Err() != nil {
		res.Error = classifyRunError(vm, &goja.InterruptedError{}, &budgetExceeded, &timedOut, ctx)
		return res
	}
	if val != nil && !goja.IsUndefined(val) && !goja.IsNull(val) {
		res.Value = normalizeForJSON(val.Export())
	}
	return res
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

func classifyRunError(vm *goja.Runtime, err error, budgetExceeded, timedOut *atomic.Bool, ctx context.Context) *ToolError {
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
		val := exc.Value()
		if obj := val.ToObject(vm); obj != nil {
			codeVal := obj.Get("code")
			msgVal := obj.Get("message")
			if codeVal != nil && !goja.IsUndefined(codeVal) && !goja.IsNull(codeVal) {
				code := codeVal.String()
				msg := exc.Error()
				if msgVal != nil && !goja.IsUndefined(msgVal) && !goja.IsNull(msgVal) {
					msg = msgVal.String()
				}
				if code != "" {
					return &ToolError{Code: code, Message: msg}
				}
			}
		}
		return &ToolError{Code: "script_error", Message: exc.Error()}
	}
	return &ToolError{Code: "script_error", Message: err.Error()}
}

func setupSandbox(
	vm *goja.Runtime,
	ctx context.Context,
	defs []ToolDef,
	invoker Invoker,
	maxCalls int,
	budgetExceeded *atomic.Bool,
	res *ScriptResult,
) error {
	rangeErrCtor := vm.Get("RangeError")
	typeErrCtor := vm.Get("TypeError")
	throwRange := func(msg string) {
		if obj, err := vm.New(rangeErrCtor, vm.ToValue(msg)); err == nil {
			panic(obj)
		}
		panic(vm.NewTypeError(msg))
	}
	throwType := func(msg string) {
		if obj, err := vm.New(typeErrCtor, vm.ToValue(msg)); err == nil {
			panic(obj)
		}
		panic(vm.NewTypeError(msg))
	}

	global := vm.GlobalObject()
	for _, name := range []string{
		"fetch", "require", "XMLHttpRequest", "WebSocket", "process",
		"setTimeout", "setInterval", "clearTimeout", "clearInterval",
		"setImmediate", "clearImmediate", "Buffer",
	} {
		_ = global.Delete(name)
	}

	disabledEval := vm.ToValue(func(goja.FunctionCall) goja.Value {
		throwType("eval is disabled in sandbox")
		return goja.Undefined()
	})
	disabledFunc := vm.ToValue(func(goja.ConstructorCall) *goja.Object {
		throwType("Function constructor is disabled in sandbox")
		return nil
	})

	// Capture real prototypes BEFORE overriding global constructors.
	objProtoVal, err := vm.RunString("Object.prototype")
	if err != nil {
		return err
	}
	arrProtoVal, err := vm.RunString("Array.prototype")
	if err != nil {
		return err
	}
	fnProtoVal, err := vm.RunString("Function.prototype")
	if err != nil {
		return err
	}
	strProtoVal, err := vm.RunString("String.prototype")
	if err != nil {
		return err
	}

	var extraProtos []*goja.Object
	for _, expr := range []string{
		"(function*(){}).constructor.prototype",
		"(async function(){}).constructor.prototype",
		"(async function*(){}).constructor.prototype",
	} {
		if v, err := vm.RunString(expr); err == nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
			if obj := v.ToObject(vm); obj != nil {
				extraProtos = append(extraProtos, obj)
			}
		}
	}

	defineLockedProp(vm, global, "eval", disabledEval, false)
	defineLockedProp(vm, global, "Function", disabledFunc, false)
	if fnProto := fnProtoVal.ToObject(vm); fnProto != nil {
		defineLockedProp(vm, fnProto, "constructor", disabledFunc, false)
	}
	for _, proto := range extraProtos {
		defineLockedProp(vm, proto, "constructor", disabledFunc, false)
		freezeObject(vm, proto)
	}

	if err := installAllocGuards(vm, global, throwRange); err != nil {
		return err
	}

	consoleObj := vm.NewObject()
	noopLog := func(goja.FunctionCall) goja.Value { return goja.Undefined() }
	_ = consoleObj.Set("log", noopLog)
	_ = consoleObj.Set("warn", noopLog)
	_ = consoleObj.Set("error", noopLog)
	freezeObject(vm, consoleObj)
	defineLockedProp(vm, global, "console", consoleObj, true)

	dawObj := vm.NewObject()
	for _, def := range defs {
		def := def
		paramOrder := schemaParamOrder(def.InputSchema)
		method := MethodName(def.Name)
		_ = dawObj.Set(method, func(call goja.FunctionCall) goja.Value {
			if res.DAWCalls >= maxCalls {
				budgetExceeded.Store(true)
				vm.Interrupt("call_budget_exceeded")
				throwType("call budget exceeded")
			}
			res.DAWCalls++

			argsJSON, err := buildArgsJSON(vm, call.Arguments, paramOrder)
			if err != nil {
				throwRange(err.Error())
			}

			toolRes := sanitizeToolResult(def.Name, invoker(ctx, def.Name, argsJSON))
			outcomeBytes, _ := json.Marshal(toolRes)
			res.Steps = append(res.Steps, Step{
				Tool:      def.Name,
				Arguments: string(argsJSON),
				Outcome:   string(outcomeBytes),
				Failed:    toolRes.Error != nil,
			})
			if toolRes.Change != nil {
				res.Changes = append(res.Changes, *toolRes.Change)
			}
			if toolRes.Error != nil {
				panic(jsToolError(vm, toolRes.Error))
			}
			return vm.ToValue(normalizeForJSON(toolRes.Value))
		})
	}
	freezeObject(vm, dawObj)
	defineLockedProp(vm, global, "daw", dawObj, true)

	// Freeze built-in prototypes last, after all prototype guards are installed.
	for _, protoVal := range []goja.Value{objProtoVal, arrProtoVal, fnProtoVal, strProtoVal} {
		freezeObject(vm, protoVal.ToObject(vm))
	}
	return nil
}

func installAllocGuards(vm *goja.Runtime, global *goja.Object, throwRange func(string)) error {
	// Guard Array(len) / new Array(len) and Array.from({length: ...}).
	origArray := vm.Get("Array")
	if origArrayObj := origArray.ToObject(vm); origArrayObj != nil {
		origFrom := origArrayObj.Get("from")
		safeArray := vm.ToValue(func(call goja.ConstructorCall) *goja.Object {
			if len(call.Arguments) == 1 {
				if n, ok := numericValue(call.Arguments[0]); ok && n > maxAllocElements {
					throwRange(fmt.Sprintf("Array length %v exceeds sandbox limit (%d)", n, maxAllocElements))
				}
			}
			obj, err := vm.New(origArray, call.Arguments...)
			if err != nil {
				panic(err)
			}
			return obj
		}).ToObject(vm)

		_ = safeArray.Set("isArray", origArrayObj.Get("isArray"))
		_ = safeArray.Set("of", origArrayObj.Get("of"))
		_ = safeArray.Set("prototype", origArrayObj.Get("prototype"))
		_ = safeArray.Set("from", func(call goja.FunctionCall) goja.Value {
			checkArrayLikeLength(vm, call.Argument(0), throwRange)
			if fn, ok := goja.AssertFunction(origFrom); ok {
				v, err := fn(origArray, call.Arguments...)
				if err != nil {
					panic(err)
				}
				return v
			}
			return goja.Undefined()
		})
		if proto := origArrayObj.Get("prototype").ToObject(vm); proto != nil {
			_ = proto.Set("constructor", safeArray)
		}
		defineLockedProp(vm, global, "Array", safeArray, false)
	}

	// Guard String.prototype.repeat.
	if strProtoVal, err := vm.RunString("String.prototype"); err == nil {
		strProto := strProtoVal.ToObject(vm)
		origRepeatVal := strProto.Get("repeat")
		if origRepeat, ok := goja.AssertFunction(origRepeatVal); ok {
			_ = strProto.Set("repeat", func(call goja.FunctionCall) goja.Value {
				count := call.Argument(0).ToFloat()
				s := call.This.String()
				if !math.IsNaN(count) && !math.IsInf(count, 0) && count > 0 {
					if count > maxAllocElements || (len(s) > 0 && float64(len(s))*count > maxAllocElements) {
						throwRange(fmt.Sprintf("String.prototype.repeat size exceeds sandbox limit (%d)", maxAllocElements))
					}
				} else if math.IsInf(count, 1) {
					throwRange("String.prototype.repeat count must be finite")
				}
				v, err := origRepeat(call.This, call.Arguments...)
				if err != nil {
					panic(err)
				}
				return v
			})
		}
	}

	// Guard Array.prototype.join against sparse/huge array expansion.
	if arrProtoVal, err := vm.RunString("Array.prototype"); err == nil {
		arrProto := arrProtoVal.ToObject(vm)
		origJoinVal := arrProto.Get("join")
		if origJoin, ok := goja.AssertFunction(origJoinVal); ok {
			_ = arrProto.Set("join", func(call goja.FunctionCall) goja.Value {
				if thisObj := call.This.ToObject(vm); thisObj != nil {
					length := thisObj.Get("length").ToInteger()
					if length > maxAllocElements {
						throwRange(fmt.Sprintf("Array.prototype.join length %d exceeds sandbox limit (%d)", length, maxAllocElements))
					}
					sepLen := 1
					if len(call.Arguments) > 0 && !goja.IsUndefined(call.Arguments[0]) {
						sepLen = len(call.Argument(0).String())
					}
					if length > 1 && sepLen > 0 && (length-1) > maxAllocElements/int64(sepLen) {
						throwRange(fmt.Sprintf("Array.prototype.join output exceeds sandbox limit (%d)", maxAllocElements))
					}
					var totalBytes int64
					if length > 1 && sepLen > 0 {
						totalBytes = (length - 1) * int64(sepLen)
					}
					for _, k := range thisObj.Keys() {
						if k == "length" {
							continue
						}
						elem := thisObj.Get(k)
						if elem != nil && !goja.IsUndefined(elem) && !goja.IsNull(elem) {
							totalBytes += int64(len(elem.String()))
							if totalBytes > 4*maxAllocElements {
								throwRange(fmt.Sprintf("Array.prototype.join output exceeds sandbox limit (%d bytes)", 4*maxAllocElements))
							}
						}
					}
				}
				v, err := origJoin(call.This, call.Arguments...)
				if err != nil {
					panic(err)
				}
				return v
			})
		}
	}

	// Guard ArrayBuffer, DataView, and all TypedArrays.
	for _, ctorName := range []string{
		"ArrayBuffer", "DataView",
		"Int8Array", "Uint8Array", "Uint8ClampedArray",
		"Int16Array", "Uint16Array",
		"Int32Array", "Uint32Array",
		"Float32Array", "Float64Array",
		"BigInt64Array", "BigUint64Array",
	} {
		orig := global.Get(ctorName)
		if orig == nil || goja.IsUndefined(orig) || goja.IsNull(orig) {
			continue
		}
		origObj := orig.ToObject(vm)
		if origObj == nil {
			continue
		}
		name := ctorName
		wrapper := vm.ToValue(func(call goja.ConstructorCall) *goja.Object {
			arg0 := call.Argument(0)
			if n, ok := numericValue(arg0); ok && n > maxAllocElements {
				throwRange(fmt.Sprintf("%s length %v exceeds sandbox limit (%d)", name, n, maxAllocElements))
			}
			checkArrayLikeLength(vm, arg0, throwRange)
			obj, err := vm.New(orig, call.Arguments...)
			if err != nil {
				panic(err)
			}
			return obj
		}).ToObject(vm)

		if bpe := origObj.Get("BYTES_PER_ELEMENT"); bpe != nil && !goja.IsUndefined(bpe) {
			_ = wrapper.Set("BYTES_PER_ELEMENT", bpe)
		}
		if of := origObj.Get("of"); of != nil && !goja.IsUndefined(of) {
			_ = wrapper.Set("of", of)
		}
		if origFrom := origObj.Get("from"); origFrom != nil && !goja.IsUndefined(origFrom) {
			if fn, ok := goja.AssertFunction(origFrom); ok {
				_ = wrapper.Set("from", func(call goja.FunctionCall) goja.Value {
					checkArrayLikeLength(vm, call.Argument(0), throwRange)
					v, err := fn(orig, call.Arguments...)
					if err != nil {
						panic(err)
					}
					return v
				})
			}
		}
		if proto := origObj.Get("prototype"); proto != nil && !goja.IsUndefined(proto) {
			_ = wrapper.Set("prototype", proto)
			if protoObj := proto.ToObject(vm); protoObj != nil {
				_ = protoObj.Set("constructor", wrapper)
			}
		}
		defineLockedProp(vm, global, ctorName, wrapper, false)
	}
	return nil
}

func checkArrayLikeLength(vm *goja.Runtime, v goja.Value, throwRange func(string)) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return
	}
	if obj := v.ToObject(vm); obj != nil {
		if l := obj.Get("length"); l != nil && !goja.IsUndefined(l) {
			if n, ok := numericValue(l); ok && n > maxAllocElements {
				throwRange(fmt.Sprintf("length %v exceeds sandbox limit (%d)", n, maxAllocElements))
			}
		}
	}
}

func numericValue(v goja.Value) (float64, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return 0, false
	}
	switch exported := v.Export().(type) {
	case int64:
		return float64(exported), true
	case float64:
		return exported, true
	default:
		return 0, false
	}
}

func defineLockedProp(vm *goja.Runtime, obj *goja.Object, name string, val goja.Value, enumerable bool) {
	enumFlag := goja.FLAG_FALSE
	if enumerable {
		enumFlag = goja.FLAG_TRUE
	}
	_ = obj.DefineDataProperty(name, val, goja.FLAG_FALSE, goja.FLAG_FALSE, enumFlag)
}

func freezeObject(vm *goja.Runtime, obj *goja.Object) {
	if obj == nil {
		return
	}
	if freezeFnVal, err := vm.RunString("Object.freeze"); err == nil {
		if freezeFn, ok := goja.AssertFunction(freezeFnVal); ok {
			_, _ = freezeFn(goja.Undefined(), obj)
		}
	}
}

func buildArgsJSON(vm *goja.Runtime, args []goja.Value, paramOrder []string) (json.RawMessage, error) {
	if len(args) == 0 {
		return json.RawMessage(`{}`), nil
	}
	if len(args) == 1 {
		arg := args[0]
		if goja.IsUndefined(arg) || goja.IsNull(arg) {
			return json.RawMessage(`{}`), nil
		}
		if len(paramOrder) == 0 {
			if obj, ok := arg.(*goja.Object); ok && obj.ClassName() == "Object" {
				raw, err := json.Marshal(obj.Export())
				if err != nil {
					return nil, err
				}
				return raw, nil
			}
			return json.RawMessage(`{}`), nil
		}
		if obj, ok := arg.(*goja.Object); ok && obj.ClassName() == "Object" {
			raw, err := json.Marshal(obj.Export())
			if err != nil {
				return nil, err
			}
			return raw, nil
		}
		payload := map[string]any{paramOrder[0]: arg.Export()}
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return raw, nil
	}

	if len(args) > len(paramOrder) {
		return nil, fmt.Errorf("too many positional arguments: expected at most %d, got %d", len(paramOrder), len(args))
	}
	payload := make(map[string]any, len(args))
	for i, arg := range args {
		if goja.IsUndefined(arg) {
			continue
		}
		payload[paramOrder[i]] = arg.Export()
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func jsToolError(vm *goja.Runtime, te *ToolError) goja.Value {
	errCtor := vm.Get("Error")
	obj, err := vm.New(errCtor, vm.ToValue(te.Message))
	if err != nil {
		obj = vm.NewObject()
		_ = obj.Set("message", te.Message)
	}
	_ = obj.Set("name", "DAWError")
	_ = obj.Set("code", te.Code)
	return obj
}

func normalizeForJSON(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}
