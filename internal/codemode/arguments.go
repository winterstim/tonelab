package codemode

import (
	"encoding/json"
	"fmt"

	"github.com/dop251/goja"
)

func buildArgsJSON(args []goja.Value, paramOrder []string) (json.RawMessage, error) {
	switch len(args) {
	case 0:
		return json.RawMessage(`{}`), nil
	case 1:
		return singleArgumentJSON(args[0], paramOrder)
	}

	if len(args) > len(paramOrder) {
		return nil, fmt.Errorf("too many positional arguments: expected at most %d, got %d", len(paramOrder), len(args))
	}
	payload := make(map[string]any, len(args))
	for i, arg := range args {
		if !goja.IsUndefined(arg) {
			payload[paramOrder[i]] = arg.Export()
		}
	}
	return json.Marshal(payload)
}

func singleArgumentJSON(arg goja.Value, paramOrder []string) (json.RawMessage, error) {
	if obj, ok := arg.(*goja.Object); ok && obj.ClassName() == "Object" {
		return json.Marshal(obj.Export())
	}
	if len(paramOrder) == 0 || goja.IsUndefined(arg) || goja.IsNull(arg) {
		return json.RawMessage(`{}`), nil
	}
	return json.Marshal(map[string]any{paramOrder[0]: arg.Export()})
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
