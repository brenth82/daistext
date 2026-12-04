//go:build daistext_gui_test

package main

import (
	"runtime"
	"testing"

	"github.com/brenth82/daistext/internal/settings"
	"github.com/lxn/walk"
	"github.com/lxn/win"
)

func TestStartupFocusAndBookCommands(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	for _, showFolder := range []bool{true, false} {
		a := &app{settings: settings.Settings{ShowFolderImport: showFolder, ShowZIPImport: true}}
		if err := a.createMainWindow(); err != nil {
			t.Fatal(err)
		}
		defer a.mw.Dispose()
		a.showMainWindow()
		want := a.openZIP
		if showFolder {
			want = a.open
		}
		if got := win.GetFocus(); got != want.Handle() {
			t.Errorf("startup focus = %v, want %v (%s)", got, want.Handle(), want.Text())
		}
		for _, command := range a.bookCommands {
			if command.Enabled() {
				t.Errorf("%s enabled before a book loads", command.Text())
			}
		}
		if got := a.bookCommands[1].Shortcut(); got != (walk.Shortcut{Modifiers: walk.ModControl | walk.ModShift, Key: walk.KeyE}) {
			t.Errorf("speech shortcut = %v", got)
		}
		a.setBookCommands(true)
		if !a.bookCommands[1].Enabled() || !a.speak.Enabled() {
			t.Error("speech commands did not become available with a book")
		}
		a.mw.Hide()
	}
}
