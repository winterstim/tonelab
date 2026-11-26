package codemode

import (
	"fmt"
	"sort"
	"strings"
)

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
	for _, name := range schemaStrings(schema["required"]) {
		set[name] = true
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
	for _, name := range schemaStrings(schema["required"]) {
		addIfProp(name)
	}
	// Positional calls use the declared order of alternatives, with value before db or percent.
	for _, alternative := range schemaAlternatives(schema["oneOf"]) {
		for _, name := range schemaStrings(alternative["required"]) {
			addIfProp(name)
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
	if enum := schemaEnum(m["enum"]); enum != "" {
		return enum
	}
	if name, ok := m["type"].(string); ok {
		return primitiveTSType(name)
	}
	names := schemaStrings(m["type"])
	if len(names) > 0 {
		parts := make([]string, len(names))
		for i, name := range names {
			parts[i] = primitiveTSType(name)
		}
		return strings.Join(parts, " | ")
	}
	return "any"
}

func schemaStrings(value any) []string {
	switch items := value.(type) {
	case []string:
		return items
	case []any:
		var names []string
		for _, item := range items {
			if name, ok := item.(string); ok {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}

func schemaAlternatives(value any) []map[string]any {
	switch items := value.(type) {
	case []map[string]any:
		return items
	case []any:
		var alternatives []map[string]any
		for _, item := range items {
			if alternative, ok := item.(map[string]any); ok {
				alternatives = append(alternatives, alternative)
			}
		}
		return alternatives
	}
	return nil
}

func schemaEnum(value any) string {
	var quoted []string
	switch items := value.(type) {
	case []string:
		for _, item := range items {
			quoted = append(quoted, fmt.Sprintf("%q", item))
		}
	case []any:
		for _, item := range items {
			quoted = append(quoted, fmt.Sprintf("%q", fmt.Sprint(item)))
		}
	}
	return strings.Join(quoted, " | ")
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
