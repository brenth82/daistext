//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/brenth82/daistext/internal/daisy"
	"github.com/brenth82/daistext/internal/export"
	"github.com/brenth82/daistext/internal/settings"
	"github.com/brenth82/daistext/internal/update"
	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var version = "0.1.0"

type app struct {
	mw                                         *walk.MainWindow
	tree                                       *walk.TreeView
	reporterCleanup                            *walk.CheckBox
	preview                                    *walk.TextEdit
	bookPanel                                  *walk.Composite
	welcome                                    *walk.Label
	status                                     *walk.Label
	format                                     *walk.ComboBox
	open, openZIP, convert, check, preferences *walk.PushButton
	speak                                      *walk.PushButton
	commands                                   [5]*walk.Action
	bookCommands                               [7]*walk.Action
	model                                      *sectionsModel
	settings                                   settings.Settings
	ctx                                        context.Context
	cancel                                     context.CancelFunc
	busy                                       bool
	workers                                    sync.WaitGroup
}

var formats = []string{"txt", "md", "html", "pdf", "brf"}

func main() {
	// Inno Setup checks this mutex before installation and uninstallation.
	mutexName, _ := windows.UTF16PtrFromString(`Local\DaisText.Running`)
	mutex, e := windows.CreateMutex(nil, false, mutexName)
	if mutex == 0 {
		walk.MsgBox(nil, "DaisText", fmt.Sprintf("Cannot initialize application: %v", e), walk.MsgBoxIconError)
		return
	}
	defer windows.CloseHandle(mutex)
	a := &app{}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	defer a.cancel()
	s, loadErr := settings.Load()
	a.settings = s
	err := a.createMainWindow()
	if err != nil {
		walk.MsgBox(nil, "DaisText", err.Error(), walk.MsgBoxIconError)
		return
	}
	if err := enableSectionCheckboxes(a.tree, func() *sectionsModel { return a.model }); err != nil {
		a.failure(err)
		a.mw.Dispose()
		return
	}
	for i, f := range formats {
		if f == s.Format {
			a.format.SetCurrentIndex(i)
		}
	}
	a.showMainWindow()
	a.mw.Closing().Attach(func(_ *bool, _ walk.CloseReason) { a.cancel() })
	if loadErr != nil {
		a.failure(loadErr)
	}
	var completedInstaller string
	if len(os.Args) == 3 && os.Args[1] == "--completed-update" {
		completedInstaller = os.Args[2]
	} else if len(os.Args) > 1 {
		a.load(os.Args[1])
	}
	a.startWorker(func() { update.CleanupInstallers(a.ctx, completedInstaller) })
	if s.AutoUpdate && update.PublicKey != "" {
		a.startWorker(func() {
			select {
			case <-time.After(2 * time.Second):
				a.mw.Synchronize(func() {
					if a.ctx.Err() == nil && !a.busy && win.IsWindowEnabled(a.mw.Handle()) {
						a.checkUpdates(false)
					}
				})
			case <-a.ctx.Done():
			}
		})
	}
	a.mw.Run()
	a.cancel()
	// Let canceled conversions remove their temporary source/output files.
	a.workers.Wait()
}

func (a *app) createMainWindow() error {
	return (MainWindow{AssignTo: &a.mw, Title: "DaisText", Visible: false, MenuItems: a.menus(), MinSize: Size{Width: 720, Height: 200}, Size: Size{Width: 920, Height: 250}, Layout: VBox{}, Children: []Widget{
		Composite{Layout: HBox{}, Children: []Widget{
			PushButton{AssignTo: &a.open, Text: "Open DAISY &folder…", Visible: a.settings.ShowFolderImport, OnClicked: a.openFolder},
			PushButton{AssignTo: &a.openZIP, Text: "Open &ZIP…", Visible: a.settings.ShowZIPImport, OnClicked: a.openBook},
			PushButton{AssignTo: &a.preferences, Text: "&Settings…", OnClicked: a.editSettings},
			PushButton{AssignTo: &a.check, Text: "Check for &updates…", OnClicked: func() { a.checkUpdates(true) }},
			HSpacer{},
		}},
		Label{AssignTo: &a.welcome, Text: "Open a DAISY folder or ZIP to select sections and convert them.\r\nFor newspaper emails with separate attachments, save the OPF, NCX, SMIL and XML files together in one folder.\r\nYou can hide either Open option in Settings. Converted files default to your Downloads folder."},
		Composite{AssignTo: &a.bookPanel, Visible: false, Layout: VBox{}, StretchFactor: 1, Children: []Widget{
			Label{Text: "&Sections (Right and Left expand or collapse, Space toggles a branch)"},
			TreeView{AssignTo: &a.tree, Accessibility: Accessibility{Name: "Sections in reading order", Description: "Right and Left expand or collapse branches. Space toggles the section and its subsections."}, OnCurrentItemChanged: a.showPreview, StretchFactor: 3},
			Composite{Layout: HBox{}, Children: []Widget{PushButton{Text: "Select &all", OnClicked: func() { a.selectAll(true) }}, PushButton{Text: "Select &none", OnClicked: func() { a.selectAll(false) }}, PushButton{Text: "Toggle selected &branch", OnClicked: a.toggleBranch}, HSpacer{}}},
			CheckBox{AssignTo: &a.reporterCleanup, Text: "Skip &reporter contact details and bios", Visible: false, OnCheckedChanged: a.showPreview},
			Label{Text: "&Preview of highlighted section:"}, TextEdit{AssignTo: &a.preview, Accessibility: Accessibility{Name: "Section preview"}, ReadOnly: true, VScroll: true, StretchFactor: 2},
			Composite{Layout: HBox{}, Children: []Widget{Label{Text: "Output &format:"}, ComboBox{AssignTo: &a.format, Accessibility: Accessibility{Name: "Output format"}, Model: formats, CurrentIndex: 0}, PushButton{AssignTo: &a.convert, Text: "&Convert selected…", Enabled: false, OnClicked: a.convertBook}, PushButton{AssignTo: &a.speak, Text: "Convert to spe&ech…", Enabled: false, OnClicked: a.speakBook}, HSpacer{}}},
		}},
		Label{AssignTo: &a.status, Text: "Open a text-bearing DAISY folder or ZIP to begin. Text exports stay on this computer."},
	}}).Create()
}

func (a *app) showMainWindow() {
	a.mw.Show()
	if a.settings.ShowFolderImport {
		a.open.SetFocus()
	} else {
		a.openZIP.SetFocus()
	}
}

func (a *app) startWorker(work func()) {
	a.workers.Add(1)
	go func() { defer a.workers.Done(); work() }()
}
func (a *app) failure(e error) {
	walk.MsgBox(a.mw, "DaisText", e.Error(), walk.MsgBoxOK|walk.MsgBoxIconError)
}

func (a *app) showAbout() {
	message := "DaisText version " + version + "\r\n\r\n" +
		"Convert selected sections of DAISY books and newspapers.\r\n\r\n" +
		"Copyright © 2026 Brent Harding\r\n" +
		"Licensed under the MIT License. Bundled tools have their own licenses.\r\n\r\n" +
		"https://github.com/brenth82/daistext"
	walk.MsgBox(a.mw, "About DaisText", message, walk.MsgBoxOK|walk.MsgBoxIconInformation)
}
func (a *app) setBusy(v bool, message string) {
	a.busy = v
	a.open.SetEnabled(!v)
	a.openZIP.SetEnabled(!v)
	a.preferences.SetEnabled(!v)
	a.check.SetEnabled(!v)
	a.setBookCommands(!v && a.model != nil)
	for _, command := range a.commands {
		command.SetEnabled(!v)
	}
	a.tree.SetEnabled(!v)
	a.reporterCleanup.SetEnabled(!v)
	a.status.SetText(message)
}
func (a *app) background(message string, work func() error, done func()) {
	a.setBusy(true, message)
	a.startWorker(func() {
		e := work()
		if a.ctx.Err() != nil {
			return
		}
		a.mw.Synchronize(func() {
			if a.ctx.Err() != nil {
				return
			}
			a.setBusy(false, "Ready.")
			if e != nil {
				a.failure(e)
				return
			}
			if done != nil {
				done()
			}
		})
	})
}
func (a *app) openFolder() {
	if a.busy {
		return
	}
	d := walk.FileDialog{Title: "Choose the folder containing the DAISY OPF or ncc.html"}
	if ok, e := d.ShowBrowseFolder(a.mw); e != nil {
		a.failure(e)
	} else if ok {
		a.load(d.FilePath)
	}
}
func (a *app) openBook() {
	if a.busy {
		return
	}
	d := walk.FileDialog{Title: "Open DAISY book", Filter: "DAISY books (*.zip;*.daisy)|*.zip;*.daisy|All files (*.*)|*.*"}
	ok, e := d.ShowOpen(a.mw)
	if e != nil {
		a.failure(e)
	} else if ok {
		a.load(d.FilePath)
	}
}
func (a *app) load(p string) {
	var b *daisy.Book
	a.background("Reading DAISY navigation and text…", func() error { var e error; b, e = daisy.Open(p); return e }, func() {
		firstLoad := a.model == nil
		m := newSectionsModel(b)
		a.model = nil
		if err := m.attach(a.tree); err != nil {
			a.bookPanel.SetVisible(false)
			a.welcome.SetVisible(true)
			a.setBookCommands(false)
			a.failure(err)
			return
		}
		a.model = m
		a.reporterCleanup.SetChecked(false)
		a.reporterCleanup.SetVisible(b.Newspaper)
		a.welcome.SetVisible(false)
		a.bookPanel.SetVisible(true)
		if firstLoad {
			a.mw.SetMinMaxSize(walk.Size{Width: 720, Height: 540}, walk.Size{})
			a.mw.SetSize(walk.Size{Width: 1000, Height: 760})
		}
		a.setBookCommands(true)
		a.mw.SetTitle(b.Title + " — DaisText")
		a.status.SetText(fmt.Sprintf("%d sections loaded. Uncheck a section to omit it and its subsections.", len(b.Sections)))
		if len(b.Sections) > 0 {
			a.tree.SetCurrentItem(m.roots[0])
			a.tree.SetFocus()
			a.showPreview()
		}
	})
}
func (a *app) showPreview() {
	if a.model == nil {
		return
	}
	item, ok := a.tree.CurrentItem().(*sectionItem)
	if ok {
		text := export.Text(a.model.book.SectionBlocks(item.index, a.reporterCleanup.Checked()))
		if len(text) > 100000 {
			text = text[:100000] + "\r\n[Preview shortened]"
		}
		a.preview.SetText(text)
	}
}
func (a *app) selectAll(v bool) {
	if a.model == nil {
		return
	}
	a.model.setAllChecked(a.tree, v)
}
func (a *app) toggleBranch() {
	if a.model == nil {
		return
	}
	item, ok := a.tree.CurrentItem().(*sectionItem)
	if !ok {
		return
	}
	a.model.toggleBranch(a.tree, item)
}
func (a *app) convertBook() {
	if a.model == nil {
		return
	}
	blocks, e := a.model.book.SelectedForExport(a.model.selectedIDs(a.tree), a.reporterCleanup.Checked())
	if e != nil {
		a.failure(e)
		return
	}
	f := formats[a.format.CurrentIndex()]
	d := walk.FileDialog{Title: "Save converted book", InitialDirPath: a.settings.OutputDirectory, FilePath: filepath.Join(a.settings.OutputDirectory, "converted."+f), Filter: strings.ToUpper(f) + " file (*." + f + ")|*." + f, Flags: 2}
	ok, e := d.ShowSave(a.mw)
	if e != nil {
		a.failure(e)
		return
	}
	if !ok {
		return
	}
	b := a.model.book
	o := a.settings.Tools
	a.background("Converting selected sections…", func() error { return export.Write(a.ctx, d.FilePath, f, b.Title, b.Language, blocks, o) }, func() {
		a.settings.Format = f
		if e := settings.Save(a.settings); e != nil {
			a.failure(e)
		}
		a.status.SetText("Saved " + d.FilePath)
		walk.MsgBox(a.mw, "Conversion complete", "Saved "+d.FilePath, walk.MsgBoxOK|walk.MsgBoxIconInformation)
	})
}
func (a *app) editSettings() {
	if a.busy {
		return
	}
	var dlg *walk.Dialog
	var auto, showZIP, showFolder, normalizeForSpeech *walk.CheckBox
	var typst, louis, table, folder *walk.LineEdit
	var braille *walk.ComboBox
	var customTable *walk.Composite
	var cells, lines *walk.NumberEdit
	var save *walk.PushButton
	s := a.settings
	const (
		ebae = iota
		ueb
		custom
	)
	brailleIndex := ebae
	if s.Tools.BrailleTable != "" {
		brailleIndex = custom
	} else if s.Tools.BrailleStandard == export.BrailleUEB {
		brailleIndex = ueb
	}
	err := (Dialog{AssignTo: &dlg, Title: "DaisText settings", Layout: VBox{}, MinSize: Size{Width: 650, Height: 400}, DefaultButton: &save, Children: []Widget{
		CheckBox{AssignTo: &auto, Text: "Automatically check for updates at &startup (ask before installing)", Checked: s.AutoUpdate},
		CheckBox{AssignTo: &showZIP, Text: "Show Open &ZIP", Checked: s.ShowZIPImport},
		CheckBox{AssignTo: &showFolder, Text: "Show Open DAISY &folder", Checked: s.ShowFolderImport},
		CheckBox{AssignTo: &normalizeForSpeech, Text: "Normalize English text for &speech (TXT, Markdown, HTML, PDF, WAV)", Checked: s.Tools.NormalizeForSpeech},
		Label{Text: "&Default output folder (blank: Downloads):"}, Composite{Layout: HBox{}, Children: []Widget{LineEdit{AssignTo: &folder, Accessibility: Accessibility{Name: "Default output folder"}, Text: s.OutputDirectory}, PushButton{Text: "Browse…", OnClicked: func() { a.pickFolder(dlg, folder) }}, PushButton{Text: "Use Downloads", OnClicked: func() { folder.SetText(settings.DownloadsDirectory()) }}}},
		Label{Text: "&Typst executable (blank: bundled tool, then PATH):"}, Composite{Layout: HBox{}, Children: []Widget{LineEdit{AssignTo: &typst, Accessibility: Accessibility{Name: "Typst executable"}, Text: s.Tools.TypstPath}, PushButton{Text: "Browse…", OnClicked: func() { a.pickTool(dlg, typst) }}}},
		Label{Text: "&Liblouis lou_translate executable (blank: bundled tool, then PATH):"}, Composite{Layout: HBox{}, Children: []Widget{LineEdit{AssignTo: &louis, Accessibility: Accessibility{Name: "Liblouis executable"}, Text: s.Tools.LouisPath}, PushButton{Text: "Browse…", OnClicked: func() { a.pickTool(dlg, louis) }}}},
		Label{Text: "&Braille translation:"},
		ComboBox{AssignTo: &braille, Accessibility: Accessibility{Name: "Braille translation"},
			Model:        []string{"Classic North American English (EBAE, contracted)", "Unified English Braille (UEB, contracted)", "Custom"},
			CurrentIndex: brailleIndex},
		Composite{AssignTo: &customTable, Visible: brailleIndex == custom, Layout: VBox{MarginsZero: true}, Children: []Widget{
			Label{Text: "Custom braille table chai&n:"},
			LineEdit{AssignTo: &table, Accessibility: Accessibility{Name: "Custom braille table chain"}, Text: s.Tools.BrailleTable},
		}},
		Composite{Layout: Grid{Columns: 4}, Children: []Widget{Label{Text: "&Cells per line:"}, NumberEdit{AssignTo: &cells, Accessibility: Accessibility{Name: "Cells per line"}, Value: float64(s.Tools.CellsPerLine), MinValue: 10, MaxValue: 120, Decimals: 0}, Label{Text: "Lines per &page:"}, NumberEdit{AssignTo: &lines, Accessibility: Accessibility{Name: "Lines per page"}, Value: float64(s.Tools.LinesPerPage), MinValue: 5, MaxValue: 100, Decimals: 0}}},
		Label{Text: "PDF requires Typst 0.14+. BRF requires Liblouis and tables; translation runs locally.\r\nManual update checks remain available when automatic checks are off."},
		Composite{Layout: HBox{}, Children: []Widget{PushButton{Text: "Speech se&ttings…", OnClicked: func() { a.editSpeechSettings(dlg) }}, HSpacer{}, PushButton{AssignTo: &save, Text: "&Save", OnClicked: func() {
			s.AutoUpdate = auto.Checked()
			s.ShowZIPImport = showZIP.Checked()
			s.ShowFolderImport = showFolder.Checked()
			s.Tools.NormalizeForSpeech = normalizeForSpeech.Checked()
			s.OutputDirectory = strings.TrimSpace(folder.Text())
			if s.OutputDirectory == "" {
				s.OutputDirectory = settings.DownloadsDirectory()
			}
			p, e := filepath.Abs(s.OutputDirectory)
			if e != nil {
				a.failure(e)
				return
			}
			s.OutputDirectory = p
			if info, e := os.Stat(p); e != nil {
				a.failure(e)
				return
			} else if !info.IsDir() {
				a.failure(fmt.Errorf("choose an existing output folder"))
				return
			}
			s.Tools.TypstPath = strings.TrimSpace(typst.Text())
			s.Tools.LouisPath = strings.TrimSpace(louis.Text())
			s.Tools.BrailleStandard = ""
			s.Tools.BrailleTable = ""
			switch braille.CurrentIndex() {
			case ueb:
				s.Tools.BrailleStandard = export.BrailleUEB
			case custom:
				s.Tools.BrailleTable = strings.TrimSpace(table.Text())
				if s.Tools.BrailleTable == "" {
					walk.MsgBox(dlg, "DaisText settings", "Enter a custom braille table chain.", walk.MsgBoxOK|walk.MsgBoxIconError)
					table.SetFocus()
					return
				}
			}
			s.Tools.CellsPerLine = int(cells.Value())
			s.Tools.LinesPerPage = int(lines.Value())
			s.Speech = a.settings.Speech
			if e := settings.Save(s); e != nil {
				a.failure(e)
				return
			}
			a.settings = s
			a.openZIP.SetVisible(s.ShowZIPImport)
			a.open.SetVisible(s.ShowFolderImport)
			dlg.Accept()
		}}, PushButton{Text: "Cancel", OnClicked: func() { dlg.Cancel() }}}},
	}}).Create(a.mw)
	if err != nil {
		a.failure(err)
		return
	}
	braille.CurrentIndexChanged().Attach(func() {
		customTable.SetVisible(braille.CurrentIndex() == custom)
	})
	dlg.Run()
}
func (a *app) pickFolder(owner walk.Form, edit *walk.LineEdit) {
	d := walk.FileDialog{Title: "Choose the default output folder"}
	if ok, e := d.ShowBrowseFolder(owner); e != nil {
		a.failure(e)
	} else if ok {
		edit.SetText(d.FilePath)
	}
}
func (a *app) pickTool(owner walk.Form, edit *walk.LineEdit) {
	d := walk.FileDialog{Title: "Choose executable", Filter: "Executables (*.exe)|*.exe"}
	if ok, e := d.ShowOpen(owner); e != nil {
		a.failure(e)
	} else if ok {
		edit.SetText(d.FilePath)
	}
}
func (a *app) checkUpdates(manual bool) {
	if a.busy {
		return
	}
	var m *update.Manifest
	a.setBusy(true, "Checking for a signed update…")
	a.startWorker(func() {
		result, e := update.Check(a.ctx, version)
		m = result
		if a.ctx.Err() != nil {
			return
		}
		a.mw.Synchronize(func() {
			if a.ctx.Err() != nil {
				return
			}
			a.setBusy(false, "Ready.")
			if e != nil {
				if manual {
					a.failure(e)
				} else {
					a.status.SetText("Automatic update check failed. Use Check for updates for details.")
				}
				return
			}
			if m == nil {
				if manual {
					walk.MsgBox(a.mw, "DaisText", "You have the latest available release.", walk.MsgBoxOK)
				}
				return
			}
			if walk.MsgBox(a.mw, "Update available", "DaisText "+m.Version+" is available. Download and install the verified update now? DaisText will close and reopen after installation.", walk.MsgBoxYesNo|walk.MsgBoxIconQuestion) != walk.DlgCmdYes {
				return
			}
			var installer string
			a.background("Downloading and verifying the update…", func() error { var e error; installer, e = update.Download(a.ctx, *m); return e }, func() {
				cmd := exec.Command(installer, "/SP-", "/SILENT", "/NORESTART", "/CURRENTUSER", "/DAISTEXTUPDATE=1")
				if e := cmd.Start(); e != nil {
					os.Remove(installer)
					a.failure(e)
					return
				}
				a.mw.Close()
			})
		})
	})
}
