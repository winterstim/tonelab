package main

import (
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/winterstim/tonelab/internal/app"
	"github.com/winterstim/tonelab/internal/config"
)

// model is the interactive screen, shaped like the agent terminals people
// already use: finished turns are printed into the terminal's own
// scrollback, and only the turn in flight, the input box and a status line
// are drawn live. Turns run in the background; esc stops one.
type model struct {
	runtime  *app.Runtime
	settings config.Config
	path     string

	input   textinput.Model
	spinner spinner.Model
	width   int
	sized   bool

	busy    bool
	started time.Time
	verb    string
	hasPlan bool
	status  app.DAWStatus
	thread  string

	history []string
	recall  int
	draft   string

	// Everything printed above the prompt this session, as a way to draw
	// it again at another width: a resize starts the terminal over.
	log []func(width int) string

	menu     []command
	menuAt   int
	picking  []app.ConversationSummary
	pickAt   int
	quitting bool
	ctrlC    time.Time
	notice   string
}

type command struct {
	name, args, help string
}

var commands = []command{
	{"/preview", "<words>", "show the plan, change nothing"},
	{"/apply", "", "carry out the last plan"},
	{"/undo", "", "ask the DAW to take back its last change"},
	{"/new", "", "start a fresh conversation"},
	{"/resume", "", "pick an earlier conversation"},
	{"/rename", "<name>", "rename this conversation"},
	{"/status", "", "is the DAW answering"},
	{"/daw", "[name]", "which DAW, or switch to another"},
	{"/settings", "[name value]", "show settings, or change one"},
	{"/theme", "[name] [light|dark]", "the look, and which background it sits on"},
	{"/help", "", "this list"},
	{"/quit", "", "leave"},
}

type (
	turnDone   struct{ response app.AgentResponse }
	statusTick app.DAWStatus
	clockTick  time.Time
)

func newModel(runtime *app.Runtime, settings config.Config, path string) model {
	input := textinput.New()
	input.Placeholder = "ask for a change, / for commands"
	input.Focus()

	dots := spinner.New()
	dots.Spinner = spinner.MiniDot

	m := model{runtime: runtime, settings: settings, path: path, input: input, spinner: dots, width: 80}
	m.repaint()
	m.log = append(m.log, func(int) string { return banner(settings) })
	if current, err := runtime.Agent.CurrentConversation(); err == nil {
		m.thread = current.Title
		for _, message := range current.Messages {
			if message.From == "you" {
				m.history = append(m.history, message.Text)
			}
		}
	}
	m.recall = len(m.history)
	return m
}

// repaint applies the theme to the widgets that keep a style of their
// own, which is what a /theme switch has to reach beyond the next print.
func (m *model) repaint() {
	m.input.Prompt = gradient("› ")
	m.input.PlaceholderStyle = theme.Muted
	// Typed text is styled too: a terminal's default foreground can be
	// grey on a light background, which left the command being typed
	// fainter than its own help line.
	m.input.TextStyle = theme.Text
	m.spinner.Style = theme.Surface
}

// fitPlaceholder keeps the hint inside the box: the text field draws
// its placeholder whole, and a box narrower than it would wrap the row.
func (m *model) fitPlaceholder() {
	const hint = "ask for a change, / for commands"
	if m.input.Width >= len(hint) {
		m.input.Placeholder = hint
		return
	}
	m.input.Placeholder = "ask for a change"
	if m.input.Width < len(m.input.Placeholder) {
		m.input.Placeholder = strings.TrimSpace(hint[:max(m.input.Width-1, 0)]) + "…"
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(textinput.Blink, m.probe(), m.spinner.Tick, tea.Println(banner(m.settings)))
}

func banner(settings config.Config) string {
	return strings.Join([]string{
		gradient("tonelab") + theme.Muted.Render("  "+settings.DAW.Backend+"  ·  "+settings.LLM.Model),
		theme.Muted.Render("say what you want changed. / lists commands, esc stops a turn, ctrl+c twice quits."),
		"",
	}, "\n")
}

// probe asks the backend, not the DAW directly: the same liveness rules
// the window uses, including recent feedback counting as proof.
func (m model) probe() tea.Cmd {
	return func() tea.Msg {
		status, err := m.runtime.Agent.GetDAWStatus()
		if err != nil {
			return statusTick(app.DAWStatus{Detail: err.Error()})
		}
		return statusTick(status)
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		// The prompt is drawn inline, and a terminal that changes width
		// (a zoom, a resize) rewraps the rows under it, so the repaint
		// lands on the wrong rows and old frames pile up, on screen and
		// in the scrollback the overflow was pushed into. The one clean
		// cure is to start the terminal over: wipe it, scrollback
		// included, and print the conversation again at the new width
		// from the backend's copy, which is the source anyway.
		changed := m.sized && msg.Width != m.width
		m.sized = true
		m.width = msg.Width
		m.input.Width = max(msg.Width-6, 4)
		m.fitPlaceholder()
		if changed {
			return m, m.redraw()
		}
		return m, nil

	case tea.KeyMsg:
		return m.key(msg)

	case statusTick:
		m.status = app.DAWStatus(msg)
		return m, tea.Tick(5*time.Second, func(time.Time) tea.Msg { return m.probe()() })

	case clockTick:
		if !m.busy {
			return m, nil
		}
		return m, tea.Tick(time.Second, func(t time.Time) tea.Msg { return clockTick(t) })

	case turnDone:
		m.busy, m.notice = false, ""
		m.hasPlan = len(msg.response.Plan) > 0
		if current, err := m.runtime.Agent.CurrentConversation(); err == nil {
			m.thread = current.Title
		}
		response := msg.response
		return m, m.print(func(width int) string { return renderTurn(response, width) })

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	}

	var cmd tea.Cmd
	m.input, cmd = typeInto(m.input, msg)
	m.refreshMenu()
	return m, cmd
}

func (m model) key(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if len(m.picking) > 0 {
		return m.pickThread(msg)
	}
	switch msg.Type {
	case tea.KeyCtrlC:
		return m.interruptKey()
	case tea.KeyEsc:
		return m.escapeKey()
	case tea.KeyUp, tea.KeyDown:
		return m.navigationKey(msg.Type == tea.KeyUp)
	case tea.KeyTab:
		if len(m.menu) > 0 {
			m.pick()
		}
		return m, nil
	case tea.KeyEnter:
		return m.enterKey()
	}
	m.notice = ""
	var cmd tea.Cmd
	m.input, cmd = typeInto(m.input, msg)
	m.refreshMenu()
	return m, cmd
}

func (m model) interruptKey() (tea.Model, tea.Cmd) {
	// Twice within a moment, as the agent terminals do, so a reflex
	// does not throw the session away.
	if time.Since(m.ctrlC) < 2*time.Second {
		m.quitting = true
		return m, tea.Quit
	}
	m.ctrlC = time.Now()
	m.notice = "ctrl+c again to quit"
	return m, nil
}

func (m model) escapeKey() (tea.Model, tea.Cmd) {
	if m.busy {
		if _, err := m.runtime.Agent.Stop(); err != nil {
			m.notice = err.Error()
			return m, nil
		}
		m.notice = "stopping"
		return m, nil
	}
	if len(m.menu) > 0 {
		m.input.SetValue("")
		m.menu = nil
	}
	return m, nil
}

func (m model) navigationKey(up bool) (tea.Model, tea.Cmd) {
	if len(m.menu) > 0 {
		if up {
			m.menuAt = (m.menuAt + len(m.menu) - 1) % len(m.menu)
		} else {
			m.menuAt = (m.menuAt + 1) % len(m.menu)
		}
		return m, nil
	}
	return m.browseHistory(up), nil
}

func (m model) enterKey() (tea.Model, tea.Cmd) {
	if len(m.menu) > 0 && !strings.Contains(strings.TrimSpace(m.input.Value()), " ") {
		chosen := m.menu[m.menuAt]
		m.pick()
		if strings.HasPrefix(chosen.args, "<") {
			return m, nil // needs words after it; optional ones do not wait
		}
	}
	text := strings.TrimSpace(m.input.Value())
	if text == "" || m.busy {
		return m, nil
	}
	m.input.SetValue("")
	m.menu = nil
	// A key typed into a setting is not something to recall with an
	// arrow, or to echo.
	if !secretLine(text) {
		m.history = append(m.history, text)
	}
	m.recall = len(m.history)
	return m.submit(text)
}

func (m *model) pick() {
	chosen := m.menu[m.menuAt]
	if chosen.args != "" {
		m.input.SetValue(chosen.name + " ")
	} else {
		m.input.SetValue(chosen.name)
	}
	m.input.CursorEnd()
	m.menu = nil
}

// refreshMenu offers the commands that start with what was typed, only
// while the line is still a bare command.
func (m *model) refreshMenu() {
	value := m.input.Value()
	m.menu = nil
	if !strings.HasPrefix(value, "/") || strings.Contains(value, " ") {
		return
	}
	for _, c := range commands {
		if strings.HasPrefix(c.name, value) {
			m.menu = append(m.menu, c)
		}
	}
	if m.menuAt >= len(m.menu) {
		m.menuAt = 0
	}
}

func (m model) browseHistory(up bool) model {
	if len(m.history) == 0 {
		return m
	}
	if m.recall == len(m.history) {
		m.draft = m.input.Value()
	}
	if up && m.recall > 0 {
		m.recall--
	} else if !up && m.recall < len(m.history) {
		m.recall++
	}
	if m.recall == len(m.history) {
		m.input.SetValue(m.draft)
	} else {
		m.input.SetValue(m.history[m.recall])
	}
	m.input.CursorEnd()
	return m
}

// submit runs a line: slash commands go straight to the backend, since
// undo after a bad command must not pass through the model that erred.
func (m model) submit(text string) (tea.Model, tea.Cmd) {
	shown := text
	if secretLine(text) {
		shown = strings.Join(strings.Fields(text)[:2], " ") + " ••••••"
	}
	echoLine := func() string { return theme.Surface.Render("› ") + theme.Text.Render(shown) }
	say := func(lines ...string) (tea.Model, tea.Cmd) {
		// One print, so the echo and its answer cannot land out of order.
		answer := indent(strings.Join(lines, "\n"))
		cmd := m.print(func(int) string { return echoLine() + "\n" + answer + "\n" })
		return m, cmd
	}
	run := func(verb string, do func() (app.AgentResponse, error)) (tea.Model, tea.Cmd) {
		m.busy, m.started, m.verb, m.notice = true, time.Now(), verb, ""
		echo := m.print(func(int) string { return echoLine() })
		return m, tea.Batch(echo, tea.Tick(time.Second, func(t time.Time) tea.Msg { return clockTick(t) }), executeTurn(do))
	}
	fields := strings.Fields(text)
	switch fields[0] {
	case "/quit", "/exit":
		m.quitting = true
		return m, tea.Quit
	case "/help":
		return say(helpText())
	case "/new":
		if _, err := m.runtime.Agent.StartConversation(); err != nil {
			return say(theme.Error.Render(err.Error()))
		}
		m.thread = ""
		return say(theme.Muted.Render("new conversation"))
	case "/status":
		status, err := m.runtime.Agent.GetDAWStatus()
		if err != nil {
			return say(theme.Error.Render(err.Error()))
		}
		m.status = status
		return say(renderStatus(status))
	case "/daw":
		if len(fields) == 1 {
			return say(renderDAW(m.runtime, m.settings))
		}
		return say(applySetting(m.runtime, "daw", fields[1]))
	case "/settings":
		return say(m.settingsCommand(text, fields))
	case "/theme":
		return say(m.themeCommand(fields))
	case "/resume":
		if message := m.prepareThreadPicker(); message != "" {
			return say(message)
		}
		echo := m.print(func(int) string { return echoLine() })
		return m, echo
	case "/rename":
		return say(m.renameCommand(text, fields))
	case "/undo":
		return run("undoing", m.runtime.Agent.Undo)
	case "/apply":
		if !m.hasPlan {
			return say(theme.Warning.Render("nothing previewed"))
		}
		return run("applying", m.runtime.Agent.ApplyPlan)
	case "/preview":
		if len(fields) == 1 {
			return say(theme.Warning.Render("/preview needs the words of a command"))
		}
		words := strings.TrimSpace(strings.TrimPrefix(text, "/preview"))
		return run("planning", func() (app.AgentResponse, error) { return m.runtime.Agent.PreviewCommand(words) })
	}
	if strings.HasPrefix(text, "/") {
		return say(theme.Error.Render("unknown command; / lists them"))
	}
	return run("thinking", func() (app.AgentResponse, error) { return m.runtime.Agent.SendCommand(text) })
}

func executeTurn(do func() (app.AgentResponse, error)) tea.Cmd {
	return func() tea.Msg {
		response, err := do()
		if err != nil {
			response.Error = &app.AgentError{Message: err.Error()}
		}
		return turnDone{response}
	}
}

func (m *model) settingsCommand(text string, fields []string) string {
	if len(fields) == 1 {
		return renderSettings(m.runtime)
	}
	if len(fields) < 3 {
		return theme.Warning.Render("/settings <name> <value>")
	}
	return applySetting(m.runtime, fields[1], strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, "/settings"), " "+fields[1])))
}

func (m *model) themeCommand(fields []string) string {
	if len(fields) == 1 {
		return renderThemes()
	}
	name, bg := fields[1], background
	if name == "light" || name == "dark" {
		name, bg = "", name
	} else if len(fields) > 2 {
		bg = fields[2]
	}
	if err := saveTheme(m.path, name, bg); err != nil {
		return theme.Error.Render(err.Error())
	}
	m.repaint()
	return gradient("tonelab") + theme.Muted.Render("  now in "+theme.Name)
}

func (m *model) renameCommand(text string, fields []string) string {
	if len(fields) == 1 {
		return theme.Warning.Render("/rename <name>")
	}
	current, err := m.runtime.Agent.CurrentConversation()
	if err != nil {
		return theme.Error.Render(err.Error())
	}
	if r, err := m.runtime.Agent.RenameConversation(current.ID, strings.TrimSpace(strings.TrimPrefix(text, "/rename"))); err != nil {
		return theme.Error.Render(err.Error())
	} else if r.Error != nil {
		return theme.Error.Render(r.Error.Message)
	}
	current, err = m.runtime.Agent.CurrentConversation()
	if err != nil {
		return theme.Error.Render(err.Error())
	}
	m.thread = current.Title
	return theme.Success.Render("renamed: " + current.Title)
}

func (m *model) prepareThreadPicker() string {
	threads, err := m.runtime.Agent.Conversations()
	if err != nil {
		return theme.Error.Render(err.Error())
	}
	if len(threads) == 0 {
		return theme.Muted.Render("no conversations yet")
	}
	m.picking, m.pickAt = threads, 0
	for i, thread := range threads {
		if thread.Active {
			m.pickAt = i
		}
	}
	return ""
}

// pickThread is the /resume list: arrows move, enter opens, esc leaves it.
func (m model) pickThread(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyUp:
		m.pickAt = (m.pickAt + len(m.picking) - 1) % len(m.picking)
	case tea.KeyDown:
		m.pickAt = (m.pickAt + 1) % len(m.picking)
	case tea.KeyEsc, tea.KeyCtrlC:
		m.picking = nil
	case tea.KeyEnter:
		chosen := m.picking[m.pickAt]
		m.picking = nil
		opened, err := m.runtime.Agent.OpenConversation(chosen.ID)
		if err != nil {
			return m, m.print(func(int) string { return indent(theme.Error.Render(err.Error())) })
		}
		m.thread = opened.Title
		m.hasPlan = false
		m.history = nil
		for _, message := range opened.Messages {
			if message.From == "you" {
				m.history = append(m.history, message.Text)
			}
		}
		m.recall = len(m.history)
		return m, m.print(func(width int) string {
			return theme.Muted.Render("resumed: "+opened.Title) + "\n" + transcript(opened, width) + "\n"
		})
	}
	return m, nil
}
