package main

import (
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

func (a *app) menus() []MenuItem {
	return []MenuItem{
		Menu{Text: "F&ile", Items: []MenuItem{
			Action{AssignTo: &a.commands[0], Text: "Open DAISY &folder…", Shortcut: Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyO}, OnTriggered: a.openFolder},
			Action{AssignTo: &a.commands[1], Text: "Open &ZIP…", Shortcut: Shortcut{Modifiers: walk.ModControl, Key: walk.KeyO}, OnTriggered: a.openBook},
			Separator{},
			Action{AssignTo: &a.bookCommands[0], Text: "&Convert selected…", Enabled: false, Shortcut: Shortcut{Modifiers: walk.ModControl, Key: walk.KeyE}, OnTriggered: a.convertBook},
			Action{AssignTo: &a.bookCommands[1], Text: "Convert to s&peech…", Enabled: false, Shortcut: Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyE}, OnTriggered: a.speakBook},
		}},
		Menu{Text: "Navi&gate", Items: []MenuItem{
			Action{AssignTo: &a.bookCommands[2], Text: "&Sections", Enabled: false, Shortcut: Shortcut{Key: walk.KeyF6}, OnTriggered: func() { a.tree.SetFocus() }},
			Action{AssignTo: &a.bookCommands[3], Text: "&Preview", Enabled: false, Shortcut: Shortcut{Modifiers: walk.ModShift, Key: walk.KeyF6}, OnTriggered: func() { a.preview.SetFocus() }},
			Action{AssignTo: &a.bookCommands[4], Text: "Output &format", Enabled: false, Shortcut: Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyF}, OnTriggered: func() { a.format.SetFocus() }},
			Separator{},
			Action{AssignTo: &a.bookCommands[5], Text: "Select &all sections", Enabled: false, Shortcut: Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyA}, OnTriggered: func() { a.selectAll(true) }},
			Action{AssignTo: &a.bookCommands[6], Text: "Clear all sectio&ns", Enabled: false, Shortcut: Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyN}, OnTriggered: func() { a.selectAll(false) }},
		}},
		Menu{Text: "Too&ls", Items: []MenuItem{
			Action{AssignTo: &a.commands[2], Text: "&Settings…", Shortcut: Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyS}, OnTriggered: a.editSettings},
			Action{AssignTo: &a.commands[3], Text: "S&peech settings…", OnTriggered: func() { a.editSpeechSettings(a.mw) }},
		}},
		Menu{Text: "&Help", Items: []MenuItem{
			Action{AssignTo: &a.commands[4], Text: "Check for &updates…", OnTriggered: func() { a.checkUpdates(true) }},
			Action{Text: "&About DaisText…", OnTriggered: a.showAbout},
		}},
	}
}

func (a *app) setBookCommands(enabled bool) {
	a.convert.SetEnabled(enabled)
	a.speak.SetEnabled(enabled)
	for _, command := range a.bookCommands {
		command.SetEnabled(enabled)
	}
}
