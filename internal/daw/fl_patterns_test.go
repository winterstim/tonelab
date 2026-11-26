package daw_test

import (
	"fmt"
	"testing"
	"time"
)

func (f *fakeFL) handlePatterns(op string, r map[string]any) map[string]any {
	count := len(f.patList)
	switch op {
	case "patlist":
		out := make([]map[string]any, 0, count)
		for i := 1; i <= count; i++ {
			out = append(out, f.patternMap(i))
		}
		return map[string]any{"patterns": out}
	case "patcreate":
		name, _ := r["name"].(string)
		idx := count + 1
		if name == "" {
			name = fmt.Sprintf("Pattern %d", idx)
		}
		f.patList = append(f.patList, fakeFLPattern{name: name, length: 16, color: 0xFA7C5C, selected: true})
		f.patterns = len(f.patList)
		f.pattern = idx
		return f.patternMap(idx)
	case "patclone":
		src := f.pattern
		if v, ok := r["pattern"].(float64); ok && int(v) > 0 {
			src = int(v)
		}
		if src < 1 || src > count {
			return map[string]any{"error": "no such pattern"}
		}
		cloned := f.patList[src-1]
		cloned.name += " (clone)"
		cloned.selected = true
		f.patList = append(f.patList, cloned)
		f.patterns = len(f.patList)
		f.pattern = len(f.patList)
		return f.patternMap(f.pattern)
	}
	pat := int(0)
	if v, ok := r["pattern"].(float64); ok {
		pat = int(v)
	}
	if pat < 1 || pat > count {
		return map[string]any{"error": "no such pattern"}
	}
	switch op {
	case "patget":
		return f.patternMap(pat)
	case "patselect":
		f.patList[pat-1].selected, _ = r["selected"].(bool)
	case "patjump":
		f.pattern = pat
		f.patList[pat-1].selected = true
	case "patname":
		f.patList[pat-1].name, _ = r["name"].(string)
	case "patcolor":
		f.patList[pat-1].color = int(r["color"].(float64)) & 0xFFFFFF
	default:
		return map[string]any{"error": "unknown pattern op"}
	}
	return map[string]any{"ok": true}
}

func (f *fakeFL) patternMap(idx int) map[string]any {
	p := f.patList[idx-1]
	return map[string]any{
		"n":        idx,
		"name":     p.name,
		"active":   f.pattern == idx,
		"length":   p.length,
		"color":    p.color,
		"selected": p.selected,
	}
}

func TestFLStudioPatterns(t *testing.T) {
	fl, _ := newFL(t)
	created, err := fl.CreatePattern("Bridge")
	if err != nil || created.Name != "Bridge" || !created.Active {
		t.Fatalf("create pattern: %+v, err=%v", created, err)
	}
	if err := fl.SetPatternColor(created.Number, "#AABBCC"); err != nil {
		t.Fatal(err)
	}
	got, err := fl.Pattern(created.Number, time.Second)
	if err != nil || got.Color != "#AABBCC" {
		t.Fatalf("pattern readback: %+v, err=%v", got, err)
	}
}
