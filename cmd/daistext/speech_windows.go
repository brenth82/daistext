package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/brenth82/daistext/internal/export"
	"github.com/brenth82/daistext/internal/settings"
	"github.com/brenth82/daistext/internal/speech"
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

func (a *app) editSpeechSettings(owner walk.Form) {
	var dlg *walk.Dialog
	var endpoint, model, key *walk.LineEdit
	var save, cancel *walk.PushButton
	s := a.settings.Speech
	oldKey, keyErr := s.APIKey()
	err := (Dialog{AssignTo: &dlg, Title: "Speech settings", Layout: VBox{}, MinSize: Size{Width: 590},
		DefaultButton: &save, CancelButton: &cancel, Children: []Widget{
			Label{Text: "API &endpoint (blank: OpenAI)"},
			LineEdit{AssignTo: &endpoint, Text: s.Endpoint, Accessibility: Accessibility{Name: "Speech API endpoint"}},
			Label{Text: "For custom servers, enter an API base URL such as http://localhost:8000/v1."},
			Label{Text: "Speech &model (blank: provider default)"},
			LineEdit{AssignTo: &model, Text: s.Model, Accessibility: Accessibility{Name: "Speech model"}},
			Label{Text: "API &key (required by OpenAI, server-dependent elsewhere)"},
			LineEdit{AssignTo: &key, Text: oldKey, PasswordMode: true, Accessibility: Accessibility{Name: "Speech API key"}},
			Composite{Layout: HBox{}, Children: []Widget{HSpacer{},
				PushButton{AssignTo: &save, Text: "&Save", OnClicked: func() {
					newEndpoint := strings.TrimSpace(endpoint.Text())
					newModel := strings.TrimSpace(model.Text())
					newKey := key.Text()
					if _, err := speech.NewClient(newEndpoint, newKey, newModel); err != nil {
						dialogMessage(dlg, "Speech settings", err.Error(), walk.MsgBoxIconError)
						endpoint.SetFocus()
						return
					}
					if newEndpoint != s.Endpoint && newKey != "" && newKey == oldKey {
						key.SetText("")
						dialogMessage(dlg, "Speech settings", "Enter the API key for the new endpoint, or leave it blank if the server allows it.", walk.MsgBoxIconInformation)
						key.SetFocus()
						return
					}
					next := a.settings
					next.Speech.Endpoint = newEndpoint
					next.Speech.Model = newModel
					if newKey != oldKey || keyErr != nil {
						if err := next.Speech.SetAPIKey(newKey); err != nil {
							dialogMessage(dlg, "Speech settings", err.Error(), walk.MsgBoxIconError)
							return
						}
					}
					if err := settings.Save(next); err != nil {
						dialogMessage(dlg, "Speech settings", err.Error(), walk.MsgBoxIconError)
						return
					}
					a.settings = next
					dlg.Accept()
				}},
				PushButton{AssignTo: &cancel, Text: "Cancel", OnClicked: func() { dlg.Cancel() }},
			}},
		}}).Create(owner)
	if err != nil {
		dialogMessage(owner, "Speech settings", err.Error(), walk.MsgBoxIconError)
		return
	}
	if keyErr != nil {
		dialogMessage(owner, "Speech settings", keyErr.Error()+". Enter a replacement key.", walk.MsgBoxIconError)
	}
	dlg.Run()
}

func dialogMessage(owner walk.Form, title, message string, icon walk.MsgBoxStyle) {
	walk.MsgBox(owner, title, message, walk.MsgBoxOK|icon)
}

func (a *app) speakBook() {
	if a.busy || a.model == nil {
		return
	}
	book := a.model.book
	blocks, err := book.SelectedForExport(a.model.selectedIDs(a.tree), a.reporterCleanup.Checked())
	if err != nil {
		a.failure(err)
		return
	}
	s := a.settings.Speech
	key, err := s.APIKey()
	if err != nil {
		a.failure(err)
		return
	}
	client, err := speech.NewClient(s.Endpoint, key, s.Model)
	if err != nil {
		a.failure(err)
		return
	}
	if client.NeedsKey() {
		a.editSpeechSettings(a.mw)
		s = a.settings.Speech
		key, err = s.APIKey()
		if err == nil {
			client, err = speech.NewClient(s.Endpoint, key, s.Model)
		}
		if err != nil {
			a.failure(err)
			return
		}
		if client.NeedsKey() {
			return
		}
	}
	voice, accepted := a.chooseVoice(client)
	if !accepted {
		return
	}
	d := walk.FileDialog{Title: "Save AI-generated speech", InitialDirPath: a.settings.OutputDirectory,
		FilePath: filepath.Join(a.settings.OutputDirectory, "converted.wav"), Filter: "WAV audio (*.wav)|*.wav", Flags: 2}
	ok, err := d.ShowSave(a.mw)
	if err != nil {
		a.failure(err)
		return
	}
	if !ok {
		return
	}
	normalize := a.settings.Tools.NormalizeForSpeech && speech.SupportsLanguage(book.Language)
	a.runSpeechConversion(d.FilePath, func(ctx context.Context, report func(int, int), status func(string)) error {
		if normalize {
			for i := range blocks {
				if err := ctx.Err(); err != nil {
					return err
				}
				blocks[i].Text = speech.Normalize(blocks[i].Text)
			}
		}
		client.OnRetry = func(part, total, attempt, maxAttempts int, err error, delay time.Duration) {
			status(fmt.Sprintf("Speech server did not answer for part %d of %d; retrying (attempt %d of %d)…",
				part, total, attempt, maxAttempts))
		}
		return client.Write(ctx, d.FilePath, export.Text(blocks), voice, report)
	})
}

func (a *app) chooseVoice(client speech.Client) (string, bool) {
	var dlg *walk.Dialog
	var voice *walk.ComboBox
	var status *walk.LineEdit
	var refresh, next, cancel *walk.PushButton
	var selection string
	ctx, stop := context.WithCancel(a.ctx)
	defer stop()
	load := func() {
		refresh.SetEnabled(false)
		setSpeechStatus(status, "Loading voices…")
		a.startWorker(func() {
			voices, err := client.Voices(ctx)
			a.mw.Synchronize(func() {
				if ctx.Err() != nil {
					return
				}
				refresh.SetEnabled(true)
				if err != nil {
					setSpeechStatus(status, "Could not load voices. Enter a voice name or use the server default.")
					return
				}
				previous := voice.Text()
				selectedFromList := voice.CurrentIndex() >= 0
				voice.SetModel(voices)
				if index := slices.Index(voices, previous); index >= 0 {
					voice.SetCurrentIndex(index)
				} else if !selectedFromList {
					voice.SetText(previous)
				} else {
					voice.SetText("")
				}
				if len(voices) == 0 {
					setSpeechStatus(status, "No voices listed. Enter a voice name or use the server default.")
				} else {
					setSpeechStatus(status, fmt.Sprintf("%d voices available. In the voice field, press Alt+Down to open the list.", len(voices)))
				}
			})
		})
	}
	err := (Dialog{AssignTo: &dlg, Title: "Convert to speech", Layout: VBox{}, MinSize: Size{Width: 610},
		DefaultButton: &next, CancelButton: &cancel, Children: []Widget{
			Label{Text: "Selected text is sent to the configured speech provider to create AI-generated audio."},
			Label{Text: "&Voice (choose or type a voice name, or leave blank for the provider default)"},
			ComboBox{AssignTo: &voice, Editable: true, Accessibility: Accessibility{Name: "Voice"}},
			PushButton{AssignTo: &refresh, Text: "&Refresh voices", OnClicked: load},
			Label{Text: "Voice &status"},
			LineEdit{AssignTo: &status, ReadOnly: true, Accessibility: Accessibility{Name: "Voice status"}},
			Composite{Layout: HBox{}, Children: []Widget{HSpacer{},
				PushButton{AssignTo: &next, Text: "&Continue…", OnClicked: func() {
					selection = strings.TrimSpace(voice.Text())
					dlg.Accept()
				}},
				PushButton{AssignTo: &cancel, Text: "Cancel", OnClicked: func() { dlg.Cancel() }},
			}},
		}}).Create(a.mw)
	if err != nil {
		a.failure(err)
		return "", false
	}
	dlg.Closing().Attach(func(_ *bool, _ walk.CloseReason) { stop() })
	dlg.Starting().Attach(load)
	accepted := dlg.Run() == walk.DlgCmdOK
	return selection, accepted
}

func (a *app) runSpeechConversion(path string, convert func(context.Context, func(int, int), func(string)) error) {
	var dlg *walk.Dialog
	var status *walk.LineEdit
	var cancelButton *walk.PushButton
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	cancelSpeech := func() {
		cancel()
		cancelButton.SetEnabled(false)
		setSpeechStatus(status, "Canceling speech conversion…")
		status.SetFocus()
	}
	err := (Dialog{AssignTo: &dlg, Title: "Generating speech", Layout: VBox{}, MinSize: Size{Width: 500},
		CancelButton: &cancelButton, Children: []Widget{
			Label{Text: "Conversion &progress"},
			LineEdit{AssignTo: &status, ReadOnly: true, Text: "Preparing selected text…", Accessibility: Accessibility{Name: "Speech conversion progress"}},
			Composite{Layout: HBox{}, Children: []Widget{HSpacer{},
				PushButton{AssignTo: &cancelButton, Text: "&Cancel conversion", OnClicked: cancelSpeech},
			}},
		}}).Create(a.mw)
	if err != nil {
		a.failure(err)
		return
	}
	a.setBusy(true, "Generating speech…")
	var finished bool
	var conversionErr error
	dlg.Closing().Attach(func(prevent *bool, _ walk.CloseReason) {
		if !finished {
			*prevent = true
			cancelSpeech()
		}
	})
	dlg.Starting().Attach(func() {
		status.SetFocus()
		a.startWorker(func() {
			result := convert(ctx, func(part, total int) {
				a.mw.Synchronize(func() {
					if !finished && ctx.Err() == nil {
						setSpeechStatus(status, fmt.Sprintf("Generating speech, part %d of %d…", part, total))
					}
				})
			}, func(message string) {
				a.mw.Synchronize(func() {
					if !finished && ctx.Err() == nil {
						setSpeechStatus(status, message)
					}
				})
			})
			a.mw.Synchronize(func() {
				if dlg.Handle() == 0 {
					return
				}
				conversionErr = result
				finished = true
				dlg.Accept()
			})
		})
	})
	dlg.Run()
	if !finished {
		return
	}
	switch {
	case conversionErr == nil:
		a.setBusy(false, "Saved "+path)
		dialogMessage(a.mw, "Speech conversion complete", "Saved AI-generated speech to "+path, walk.MsgBoxIconInformation)
	case ctx.Err() != nil:
		a.setBusy(false, "Speech conversion canceled.")
		dialogMessage(a.mw, "Speech conversion canceled", "Speech conversion canceled.", walk.MsgBoxIconInformation)
	default:
		a.setBusy(false, "Speech conversion failed.")
		a.failure(conversionErr)
	}
	a.speak.SetFocus()
}
