package agent

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

type undoEntry struct {
	Track   int    `json:"track"`
	Param   string `json:"param"`
	Value   any    `json:"value"`
	restore func(context.Context) bool
}

type undoGroup struct {
	entries []undoEntry
	script  string
}

type journalKey struct{}

type undoJournal struct {
	mu     sync.Mutex
	groups []*undoGroup
}

// GroupWrites groups changes made within one agent turn or applied plan.
func GroupWrites(ctx context.Context) context.Context {
	return context.WithValue(ctx, journalKey{}, &undoGroup{})
}

func (t *Tools) recordWrite(ctx context.Context, entry undoEntry) {
	j := t.journalFor(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	group, _ := ctx.Value(journalKey{}).(*undoGroup)
	if group == nil {
		id, _ := ctx.Value(scriptKey{}).(string)
		if n := len(j.groups); id != "" && n > 0 && j.groups[n-1].script == id {
			group = j.groups[n-1]
		} else {
			group = &undoGroup{script: id}
		}
	}
	if n := len(j.groups); n == 0 || j.groups[n-1] != group {
		j.groups = append(j.groups, group)
		if len(j.groups) > 100 {
			j.groups[0] = nil
			j.groups = j.groups[1:]
		}
	}
	group.entries = append(group.entries, entry)
}

func (t *Tools) undoRecorded(ctx context.Context) (Result, bool) {
	j := t.journalFor(ctx)
	j.mu.Lock()
	defer j.mu.Unlock()
	n := len(j.groups)
	if n == 0 {
		return Result{}, false
	}
	group := j.groups[n-1]
	restored := make([]undoEntry, 0, len(group.entries))
	confirmed := true
	for len(group.entries) > 0 {
		i := len(group.entries) - 1
		entry := group.entries[i]
		if !entry.restore(ctx) {
			confirmed = false
			break
		}
		restored = append(restored, entry)
		group.entries[i] = undoEntry{}
		group.entries = group.entries[:i]
	}
	if len(group.entries) == 0 {
		j.groups[n-1] = nil
		j.groups = j.groups[:n-1]
	}
	return Result{Value: map[string]any{"restored": restored, "confirmed": confirmed}}, true
}

// UndoSession owns the journal for one MCP connection.
type (
	UndoSession    struct{ journal undoJournal }
	undoSessionKey struct{}
	scriptKey      struct{}
)

// ScriptWrites links consecutive writes carrying the same host script ID.
func ScriptWrites(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, scriptKey{}, id)
}

// Context scopes subsequent writes and undos to this session.
func (s *UndoSession) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, undoSessionKey{}, s)
}

func (t *Tools) journalFor(ctx context.Context) *undoJournal {
	if s, ok := ctx.Value(undoSessionKey{}).(*UndoSession); ok {
		return &s.journal
	}
	return &t.journal
}

type fxWriter interface {
	ReadFXParam(int, int, int, time.Duration) (float64, error)
	SetFXParam(int, int, int, float64) error
	ConfirmFXParam(int, int, int, time.Duration) (float64, error)
}

// WriteFX records the prior value for both the agent and MCP write paths.
func (t *Tools) WriteFX(ctx context.Context, track, fx, param int, name string, value float64) error {
	source := t.daw.(fxWriter)
	old, err := source.ReadFXParam(track, fx, param, readTimeout)
	if err != nil {
		return err
	}
	if err = source.SetFXParam(track, fx, param, value); err != nil {
		return err
	}
	if old != value {
		t.recordWrite(ctx, undoEntry{Track: track, Param: fmt.Sprintf("fx:%d:%s", fx, asName(name)), Value: old, restore: func(context.Context) bool {
			if err := source.SetFXParam(track, fx, param, old); err != nil {
				return false
			}
			got, err := source.ConfirmFXParam(track, fx, param, confirmTimeout)
			return err == nil && math.Abs(got-old) <= 1e-6
		}})
	}
	return nil
}

// WriteGroup lets a serialized caller reuse one journal group across calls.
type WriteGroup struct{ group undoGroup }

// Context adds this write group to the caller's context.
func (g *WriteGroup) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, journalKey{}, &g.group)
}

// Recorded reports whether the call added an entry to this group.
func (s *UndoSession) Recorded(g *WriteGroup, call func()) bool {
	s.journal.mu.Lock()
	before := len(g.group.entries)
	s.journal.mu.Unlock()
	call()
	s.journal.mu.Lock()
	defer s.journal.mu.Unlock()
	return len(g.group.entries) > before
}
