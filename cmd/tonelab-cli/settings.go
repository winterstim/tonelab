package main

import (
	"fmt"
	"strings"

	"github.com/winterstim/tonelab/internal/app"
)

// settingFields is what /settings shows and sets, in the order the window
// shows them. Each knows how to read itself from the settings and write a
// typed value back; keys are never read back, only replaced.
type settingField struct {
	name, help string
	get        func(app.Settings) string
	set        func(*app.Settings, string) error
	secret     bool
}

var settingFields = []settingField{
	{
		name: "url", help: "model endpoint, OpenAI-compatible",
		get: func(s app.Settings) string { return s.BaseURL },
		set: func(s *app.Settings, v string) error { s.BaseURL = v; return nil },
	},
	{
		name: "model", help: "model name at that endpoint",
		get: func(s app.Settings) string { return s.Model },
		set: func(s *app.Settings, v string) error { s.Model = v; return nil },
	},
	{
		name: "key", help: "api key for the endpoint; off removes it", secret: true,
		get: func(s app.Settings) string { return setOrNot(s.APIKeySet) },
	},
	{
		name: "preview", help: "propose every command before running it, on or off",
		get: func(s app.Settings) string { return onOff(s.PreviewByDefault) },
		set: func(s *app.Settings, v string) error { return setBool(&s.PreviewByDefault, v) },
	},
	{
		name: "search", help: "web search provider, or off",
		get: func(s app.Settings) string { return orOff(s.SearchProvider) },
		set: func(s *app.Settings, v string) error {
			if v == "off" {
				v = ""
			}
			s.SearchProvider = v
			return nil
		},
	},
	{
		name: "search_url", help: "the search provider's address, for a local one",
		get: func(s app.Settings) string { return s.SearchURL },
		set: func(s *app.Settings, v string) error { s.SearchURL = v; return nil },
	},
	{
		name: "search_key", help: "api key for the search provider; off removes it and turns search off", secret: true,
		get: func(s app.Settings) string { return setOrNot(s.SearchKeySet) },
	},
}

func setOrNot(set bool) string {
	if set {
		return "set"
	}
	return "not set"
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func orOff(v string) string {
	if v == "" {
		return "off"
	}
	return v
}

func setBool(target *bool, v string) error {
	switch strings.ToLower(v) {
	case "on", "true", "yes":
		*target = true
	case "off", "false", "no":
		*target = false
	default:
		return fmt.Errorf("%q is not on or off", v)
	}
	return nil
}

// renderSettings is the whole table, the way the window's settings screen
// lays it out, with keys shown as set or not and never as themselves.
func renderSettings(runtime *app.Runtime) string {
	current, err := runtime.Settings.Get()
	if err != nil {
		return theme.Error.Render(err.Error())
	}
	var lines []string
	for _, f := range settingFields {
		value := f.get(current)
		shown := theme.Text.Render(value)
		if value == "" {
			value, shown = "empty", theme.Muted.Render("empty")
		}
		pad := strings.Repeat(" ", max(34-len(value), 2))
		lines = append(lines, theme.Surface.Render(fmt.Sprintf("%-12s", f.name))+shown+pad+theme.Muted.Render(f.help))
	}
	lines = append(lines, "", theme.Muted.Render("/settings <name> <value> changes one. DAW backends: "+strings.Join(current.DAWAvailable, ", ")+"; search providers: "+strings.Join(current.SearchAvailable, ", ")))
	return strings.Join(lines, "\n")
}

// applySetting writes one field through the same service the window
// uses, so validation and what applies without a restart are decided in
// one place.
func applySetting(runtime *app.Runtime, name, value string) string {
	current, err := runtime.Settings.Get()
	if err != nil {
		return theme.Error.Render(err.Error())
	}
	var apiKey, searchKey string
	found := false
	for _, f := range settingFields {
		if f.name != name {
			continue
		}
		found = true
		// "off" is how a key is removed from a prompt: an empty value would
		// read as "keep", and the key itself is never shown to be cleared.
		switch {
		case f.name == "key" && value == "off":
			current.DropAPIKey = true
		case f.name == "key":
			apiKey = value
		case f.name == "search_key" && value == "off":
			current.DropSearchKey = true
		case f.name == "search_key":
			searchKey = value
		default:
			if err := f.set(&current, value); err != nil {
				return theme.Error.Render(err.Error())
			}
		}
	}
	if !found {
		return theme.Error.Render("no setting called " + name + "; /settings lists them")
	}
	result, err := runtime.Settings.Save(current, apiKey, searchKey)
	if err != nil {
		return theme.Error.Render(err.Error())
	}
	if result.Error != nil {
		return theme.Error.Render(result.Error.Message)
	}
	if result.RestartNeeded {
		return theme.Warning.Render(result.Message)
	}
	return theme.Success.Render(result.Message)
}

func isSecret(name string) bool {
	for _, f := range settingFields {
		if f.name == name && f.secret {
			return true
		}
	}
	return false
}
