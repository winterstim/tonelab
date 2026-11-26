package codemode

import (
	"context"
	"encoding/json"
	"sync/atomic"

	"github.com/dop251/goja"
)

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

	prototypes, err := corePrototypes(vm)
	if err != nil {
		return err
	}
	extraProtos := constructorPrototypes(vm)

	defineLockedProp(vm, global, "eval", disabledEval, false)
	defineLockedProp(vm, global, "Function", disabledFunc, false)
	if fnProto := prototypes[2]; fnProto != nil {
		defineLockedProp(vm, fnProto, "constructor", disabledFunc, false)
	}
	for _, proto := range extraProtos {
		defineLockedProp(vm, proto, "constructor", disabledFunc, false)
		freezeObject(vm, proto)
	}

	installAllocGuards(vm, global, throwRange)

	consoleObj := vm.NewObject()
	noopLog := func(goja.FunctionCall) goja.Value { return goja.Undefined() }
	_ = consoleObj.Set("log", noopLog)
	_ = consoleObj.Set("warn", noopLog)
	_ = consoleObj.Set("error", noopLog)
	freezeObject(vm, consoleObj)
	defineLockedProp(vm, global, "console", consoleObj, true)

	installDAWBindings(vm, ctx, defs, invoker, maxCalls, budgetExceeded, res, throwRange, throwType)

	// Freeze built-in prototypes last, after all prototype guards are installed.
	for _, proto := range prototypes {
		freezeObject(vm, proto)
	}
	return nil
}

func corePrototypes(vm *goja.Runtime) ([]*goja.Object, error) {
	// Capture real prototypes before replacing their global constructors.
	var prototypes []*goja.Object
	for _, name := range []string{"Object.prototype", "Array.prototype", "Function.prototype", "String.prototype"} {
		value, err := vm.RunString(name)
		if err != nil {
			return nil, err
		}
		prototypes = append(prototypes, value.ToObject(vm))
	}
	return prototypes, nil
}

func constructorPrototypes(vm *goja.Runtime) []*goja.Object {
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

	return extraProtos
}

func installDAWBindings(vm *goja.Runtime, ctx context.Context, defs []ToolDef, invoker Invoker, maxCalls int, budgetExceeded *atomic.Bool, res *ScriptResult, throwRange, throwType func(string)) {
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

			argsJSON, err := buildArgsJSON(call.Arguments, paramOrder)
			if err != nil {
				throwRange(err.Error())
			}

			toolRes := sanitizeToolResult(def.Name, invoker(ctx, def.Name, argsJSON))
			outcomeBytes, err := json.Marshal(toolRes)
			if err != nil {
				throwType("DAW tool result cannot be encoded")
			}
			recordScriptStep(res, def.Name, argsJSON, outcomeBytes, toolRes)
			if toolRes.Error != nil {
				panic(jsToolError(vm, toolRes.Error))
			}
			return vm.ToValue(normalizeForJSON(toolRes.Value))
		})
	}
	freezeObject(vm, dawObj)
	defineLockedProp(vm, vm.GlobalObject(), "daw", dawObj, true)
}

func recordScriptStep(res *ScriptResult, toolName string, argsJSON, outcomeBytes []byte, toolRes ToolResult) {
	res.Steps = append(res.Steps, Step{
		Tool:      toolName,
		Arguments: string(argsJSON),
		Outcome:   string(outcomeBytes),
		Failed:    toolRes.Error != nil,
	})
	if toolRes.Change != nil {
		res.Changes = append(res.Changes, *toolRes.Change)
	}
}
