package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/winterstim/tonelab/internal/app"
	"github.com/winterstim/tonelab/internal/config"
)

// transcript is the conversation as the prompt would have printed it,
// laid out for the given width.
func transcript(thread app.Conversation, width int) string {
	var lines []string
	for _, message := range thread.Messages {
		if message.From == "you" {
			lines = append(lines, theme.Surface.Render("› ")+theme.Text.Render(message.Text))
		} else {
			lines = append(lines, indent(renderTurnBody(app.AgentResponse{Message: message.Text, Changed: message.Changed, Plan: message.Plan, Error: message.Error}, width-4)))
		}
	}
	return strings.Join(lines, "\n")
}

// print shows text above the prompt and keeps how to draw it again.
// Kept bounded: a session that ran for days should not redraw all of it.
func (m *model) print(render func(width int) string) tea.Cmd {
	m.log = append(m.log, render)
	if len(m.log) > 200 {
		m.log = m.log[len(m.log)-200:]
	}
	return tea.Println(render(m.width))
}

// redraw wipes the terminal, scrollback included, and prints this
// session's output again at the new width. Only what was on screen comes
// back, laid out afresh, so the terminal reads as it did before the
// resize rather than as a replay of the whole thread.
func (m model) redraw() tea.Cmd {
	var body strings.Builder
	for _, render := range m.log {
		body.WriteString(render(m.width))
		body.WriteString("\n")
	}
	// The wipe is written directly, screen then scrollback then home,
	// because the rows a resize rewrapped have already scrolled off by
	// the time the renderer would act. Not tea.ClearScreen after it:
	// Terminal.app treats a screen clear as a push into the scrollback,
	// so a second one would leave a screenful of blank rows above. The
	// print that follows makes the renderer draw the prompt again.
	return tea.Sequence(
		func() tea.Msg {
			// If stdout closed, the terminal can no longer be redrawn.
			os.Stdout.WriteString("\x1b[2J\x1b[3J\x1b[H") //nolint:errcheck,gosec
			return nil
		},
		tea.Println(strings.TrimRight(body.String(), "\n")),
	)
}

func (m model) View() string {
	if m.quitting {
		return ""
	}
	var parts []string
	if len(m.picking) > 0 {
		return m.threadPickerView()
	}
	if m.busy {
		elapsed := int(time.Since(m.started).Seconds())
		parts = append(parts, m.spinner.View()+" "+theme.Surface.Render(m.verb)+theme.Muted.Render(fmt.Sprintf("  %ds  ·  esc to stop", elapsed)))
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color(paletteAt(0.6))).Padding(0, 1).Width(max(m.width-2, 8))
	parts = append(parts, box.Render(m.input.View()))
	if len(m.menu) > 0 {
		for i, c := range m.menu {
			name := " " + c.name
			if c.args != "" {
				name += " " + c.args
			}
			mark := " "
			if i == m.menuAt {
				mark = theme.Surface.Render("▸")
			}
			parts = append(parts, mark+theme.Text.Render(fmt.Sprintf("%-21s", name))+theme.Muted.Render(c.help))
		}
	} else {
		parts = append(parts, statusLine(m))
	}
	return m.fit(parts)
}

func (m model) threadPickerView() string {
	var parts []string
	parts = append(parts, theme.Text.Render("  which conversation?")+theme.Muted.Render("  ↑ ↓ enter, esc to stay"))
	for i, t := range m.picking {
		mark := "  "
		if i == m.pickAt {
			mark = theme.Surface.Render("▸ ")
		}
		title := t.Title
		if t.Active {
			title += theme.Muted.Render("  (open)")
		}
		parts = append(parts, "  "+mark+theme.Text.Render(title))
	}
	return m.fit(parts)
}

// fit truncates every row to the terminal's width. The prompt is drawn
// inline, and a row the terminal has to wrap makes the frame one row
// taller than the renderer believes, so each repaint drifts down and
// leaves a copy of the frame behind.
func (m model) fit(rows []string) string {
	cut := lipgloss.NewStyle().MaxWidth(max(m.width, 1))
	for i, row := range rows {
		rows[i] = cut.Render(row)
	}
	return strings.Join(rows, "\n")
}

func statusLine(m model) string {
	daw := theme.Error.Render("○ " + m.settings.DAW.Backend)
	if m.status.Connected {
		daw = theme.Success.Render("● " + m.settings.DAW.Backend)
	}
	right := m.notice
	if right == "" && m.thread != "" {
		right = m.thread
	}
	return "  " + daw + theme.Muted.Render("  ·  "+m.settings.LLM.Model+"  ·  "+right)
}

func renderTurn(r app.AgentResponse, width int) string {
	var out []string
	for _, step := range r.Steps {
		call, summary := describeStep(step)
		mark := theme.Surface.Render("• ")
		if step.Failed {
			mark = theme.Error.Render("• ")
		}
		out = append(out, mark+theme.Text.Render(call))
		if summary != "" {
			out = append(out, theme.Muted.Render("  ⎿ "+summary))
		}
	}
	if len(out) > 0 {
		out = append(out, "")
	}
	body := renderTurnBody(r, width-4)
	if body != "" {
		out = append(out, body)
	}
	return indent(strings.Join(out, "\n")) + "\n"
}

func renderTurnBody(r app.AgentResponse, width int) string {
	message := r.Message
	r.Message = ""
	rest := renderResponse(r)
	var out []string
	if message != "" {
		out = append(out, markdown(strings.TrimSpace(message), max(width, 20)))
	}
	if rest != "" {
		out = append(out, rest)
	}
	return strings.Join(out, "\n")
}

const indentation = "  "

func indent(text string) string {
	return indentation + strings.ReplaceAll(text, "\n", "\n"+indentation)
}

func typeInto(input textinput.Model, msg tea.Msg) (textinput.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok || key.Type != tea.KeyRunes || len(key.Runes) < 2 {
		return input.Update(msg)
	}
	// Runes that arrive together, as a paste does, are fed one at a time:
	// the text field matches keys by name, and a batch spelling "up" or
	// "end" would be taken for the key of that name and vanish.
	var cmds []tea.Cmd
	for _, r := range key.Runes {
		var cmd tea.Cmd
		input, cmd = input.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		cmds = append(cmds, cmd)
	}
	return input, tea.Batch(cmds...)
}

func helpText() string {
	var lines []string
	for _, c := range commands {
		name := c.name
		if c.args != "" {
			name += " " + c.args
		}
		lines = append(lines, theme.Surface.Render(fmt.Sprintf("%-18s", name))+theme.Muted.Render(c.help))
	}
	lines = append(lines, "", theme.Muted.Render("↑ ↓ earlier commands  ·  esc stops a turn  ·  ctrl+c twice quits"))
	return strings.Join(lines, "\n")
}

func renderDAW(runtime *app.Runtime, settings config.Config) string {
	current, err := runtime.Settings.Get()
	if err != nil {
		return theme.Error.Render(err.Error())
	}
	var lines []string
	for _, name := range current.DAWAvailable {
		if name == settings.DAW.Backend {
			lines = append(lines, theme.Success.Render("● "+name)+theme.Muted.Render("  in use"))
		} else {
			lines = append(lines, theme.Muted.Render("○ "+name))
		}
	}
	lines = append(lines, theme.Muted.Render("/daw <name> switches; the DAW itself must be set up for Tonelab as the README describes"))
	return strings.Join(lines, "\n")
}

// secretLine is a /settings line carrying a key.
func secretLine(text string) bool {
	fields := strings.Fields(text)
	return len(fields) >= 3 && fields[0] == "/settings" && isSecret(fields[1])
}
