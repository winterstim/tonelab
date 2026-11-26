package codemode

import (
	"fmt"
	"math"

	"github.com/dop251/goja"
)

func installAllocGuards(vm *goja.Runtime, global *goja.Object, throwRange func(string)) {
	guardArray(vm, global, throwRange)
	guardRepeat(vm, throwRange)
	guardJoin(vm, throwRange)
	for _, ctorName := range []string{
		"ArrayBuffer", "DataView",
		"Int8Array", "Uint8Array", "Uint8ClampedArray",
		"Int16Array", "Uint16Array",
		"Int32Array", "Uint32Array",
		"Float32Array", "Float64Array",
		"BigInt64Array", "BigUint64Array",
	} {
		guardBufferConstructor(vm, global, ctorName, throwRange)
	}
}

func guardArray(vm *goja.Runtime, global *goja.Object, throwRange func(string)) {
	origArray := vm.Get("Array")
	origArrayObj := origArray.ToObject(vm)
	if origArrayObj == nil {
		return
	}

	origFrom := origArrayObj.Get("from")
	safeArray := vm.ToValue(func(call goja.ConstructorCall) *goja.Object {
		if n, ok := numericValue(call.Argument(0)); len(call.Arguments) == 1 && ok && n > maxAllocElements {
			throwRange(fmt.Sprintf("Array length %v exceeds sandbox limit (%d)", n, maxAllocElements))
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

func guardRepeat(vm *goja.Runtime, throwRange func(string)) {
	strProtoVal, err := vm.RunString("String.prototype")
	if err != nil {
		return
	}
	strProto := strProtoVal.ToObject(vm)
	origRepeatVal := strProto.Get("repeat")
	origRepeat, ok := goja.AssertFunction(origRepeatVal)
	if !ok {
		return
	}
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

func guardJoin(vm *goja.Runtime, throwRange func(string)) {
	arrProtoVal, err := vm.RunString("Array.prototype")
	if err != nil {
		return
	}
	arrProto := arrProtoVal.ToObject(vm)
	origJoinVal := arrProto.Get("join")
	origJoin, ok := goja.AssertFunction(origJoinVal)
	if !ok {
		return
	}
	_ = arrProto.Set("join", func(call goja.FunctionCall) goja.Value {
		checkJoinSize(vm, call, throwRange)
		v, err := origJoin(call.This, call.Arguments...)
		if err != nil {
			panic(err)
		}
		return v
	})
}

func checkJoinSize(vm *goja.Runtime, call goja.FunctionCall, throwRange func(string)) {
	obj := call.This.ToObject(vm)
	if obj == nil {
		return
	}
	length := obj.Get("length").ToInteger()
	if length > maxAllocElements {
		throwRange(fmt.Sprintf("Array.prototype.join length %d exceeds sandbox limit (%d)", length, maxAllocElements))
	}
	separatorBytes := 1
	if arg := call.Argument(0); !goja.IsUndefined(arg) {
		separatorBytes = len(arg.String())
	}
	separatorCount := max(0, length-1)
	if separatorBytes > 0 && separatorCount > maxAllocElements/int64(separatorBytes) {
		throwRange(fmt.Sprintf("Array.prototype.join output exceeds sandbox limit (%d)", maxAllocElements))
	}
	totalBytes := separatorCount * int64(separatorBytes)
	for _, name := range obj.Keys() {
		if name == "length" {
			continue
		}
		elem := obj.Get(name)
		if elem == nil || goja.IsUndefined(elem) || goja.IsNull(elem) {
			continue
		}
		totalBytes += int64(len(elem.String()))
		if totalBytes > 4*maxAllocElements {
			throwRange(fmt.Sprintf("Array.prototype.join output exceeds sandbox limit (%d bytes)", 4*maxAllocElements))
		}
	}
}

func guardBufferConstructor(vm *goja.Runtime, global *goja.Object, ctorName string, throwRange func(string)) {
	orig := global.Get(ctorName)
	if orig == nil || goja.IsUndefined(orig) || goja.IsNull(orig) {
		return
	}
	origObj := orig.ToObject(vm)
	if origObj == nil {
		return
	}
	wrapper := vm.ToValue(func(call goja.ConstructorCall) *goja.Object {
		arg0 := call.Argument(0)
		if n, ok := numericValue(arg0); ok && n > maxAllocElements {
			throwRange(fmt.Sprintf("%s length %v exceeds sandbox limit (%d)", ctorName, n, maxAllocElements))
		}
		checkArrayLikeLength(vm, arg0, throwRange)
		obj, err := vm.New(orig, call.Arguments...)
		if err != nil {
			panic(err)
		}
		return obj
	}).ToObject(vm)

	copyBufferConstructorProperties(vm, orig, origObj, wrapper, throwRange)
	if proto := origObj.Get("prototype"); proto != nil && !goja.IsUndefined(proto) {
		_ = wrapper.Set("prototype", proto)
		if protoObj := proto.ToObject(vm); protoObj != nil {
			_ = protoObj.Set("constructor", wrapper)
		}
	}
	defineLockedProp(vm, global, ctorName, wrapper, false)
}

func copyBufferConstructorProperties(vm *goja.Runtime, orig goja.Value, origObj, wrapper *goja.Object, throwRange func(string)) {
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
	if err := obj.DefineDataProperty(name, val, goja.FLAG_FALSE, goja.FLAG_FALSE, enumFlag); err != nil {
		panic(vm.NewGoError(err))
	}
}

func freezeObject(vm *goja.Runtime, obj *goja.Object) {
	if obj == nil {
		return
	}
	freezeFnVal, err := vm.RunString("Object.freeze")
	if err != nil {
		panic(vm.NewGoError(err))
	}
	freezeFn, ok := goja.AssertFunction(freezeFnVal)
	if !ok {
		panic(vm.NewTypeError("Object.freeze is unavailable"))
	}
	if _, err := freezeFn(goja.Undefined(), obj); err != nil {
		panic(vm.NewGoError(err))
	}
}
