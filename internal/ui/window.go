// Package ui is the program's window.
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nomad-software/qute"
	"github.com/nomad-software/qute/qtcore"
	"github.com/nomad-software/qute/qtgui"
	"github.com/nomad-software/qute/qtwidgets"

	"github.com/nomad-software/delta/internal/diff"
	"github.com/nomad-software/delta/internal/git"
	"github.com/nomad-software/delta/internal/instance"
	"github.com/nomad-software/delta/internal/settings"
)

// Window is the program's main window.
type Window struct {
	qtwidgets.QMainWindowBase
	// path is where the settings are saved.
	path   string
	config settings.Settings
	icon   *qtgui.QIcon

	// views shows the changes, or the history in their place while
	// showHistory is on.
	views   *qtwidgets.QStackedWidget
	changes *changesView
	history *historyView
	// toolbar is the bar of buttons under the menus, and bar the dropdowns of
	// the repositories and branches at its right.
	toolbar *qtwidgets.QToolBar
	bar     *repoBar
	// where and said are the status bar's text: what branch is checked out, and
	// what last happened.
	where, said *qtwidgets.QLabel

	// repo is the repository open, or nil, and status what was last read of it.
	repo   *git.Repo
	status git.Status
	// mergeFilled says that the message git prepared for the merge in progress
	// has been offered.
	mergeFilled bool
	// chooseFirst says that a repository has just been opened, so that the first
	// rescan's first unstaged file is chosen, if there is one.
	chooseFirst bool

	// busy says that a git command that changes something is running, during
	// which no other can be started.
	busy bool
	// reading says that what a dialog needs is being read in the background,
	// during which no other dialog's is (readFirst).
	reading bool
	// stashes is how many stashes there are, quickFix what a quick fix would
	// do, and canUncommit whether the last commit can be taken back, as the
	// last rescan read.
	stashes     int
	quickFix    git.QuickFix
	canUncommit bool
	// localBranches are the local branches, as the last rescan read, among
	// which the main branch is found.
	localBranches []string
	// opens counts the repositories asked for, so that only the latest one
	// looked for in the background is opened, and finding how many are being
	// looked for.
	opens, finding int
	// rescans and diffs count the requests for each, so that the answer to any
	// but the latest, which may be about something else by now, is dropped.
	rescans, diffs int
	// working is how many pieces of work are going on in the background, which
	// progress, under the toolbar, shows.
	working  int
	progress *progress

	// The menus' actions, many of them the toolbar's too. repoOnly are those
	// needing only an open repository.
	repoOnly []*qtgui.QAction
	open     *qtgui.QAction
	// The Branch menu's.
	newBranchAction, checkoutAction, finishAction, showHistory   *qtgui.QAction
	abortMerge, continueRebase, skipRebase, abortRebase, discard *qtgui.QAction
	// The Commit menu's.
	rescan, stageAll, stageSelected, unstageSelected, unstageAll, commit, quickFixAction, uncommit *qtgui.QAction
	// The Stash menu's.
	stashAction, applyStashAction, popStashAction, dropStashAction *qtgui.QAction
	// The Remote menu's.
	pull, push, forcePush, tagAction *qtgui.QAction

	// What the buttons do, where it is not a menu's action. pushButton pushes,
	// forcing it if Force push is ticked, as the Remote menu's Push, on Ctrl+P,
	// never does. forceToggle is the toolbar's Push's option to force it, ticked
	// with the Force push checkbox.
	pushButton, forceToggle *qtgui.QAction
	// unstaging says that the Stage All button beside the message is Unstage
	// All, as it is while everything is staged.
	unstaging bool

	// confirm asks before doing what can't be taken back, and failed tells of a
	// failure. Tests replace them.
	confirm func(title, text string) bool
	failed  func(title, text string)
}

// NewWindow makes the window, with its settings kept at the path. Start shows it.
func NewWindow(path string) *Window {
	w := &Window{path: path, config: settings.Load(path)}
	qtwidgets.NewQMainWindowWith(w, nil)
	w.confirm = func(title, text string) bool { return askYesNo(w, title, text) }
	w.failed = func(title, text string) { showError(w, title, text) }
	// The desktop's own look is left alone unless another is chosen.
	if w.config.Theme != "" {
		applyTheme(w.config.Theme)
	}
	w.icon = newAppIcon()
	w.SetWindowIcon(w.icon)
	qtgui.QGuiApplicationSetWindowIcon(w.icon)
	w.Resize(w.config.Width, w.config.Height)

	w.changes = newChangesView(w.config)
	w.history = newHistoryView(w.config)
	w.views = qtwidgets.NewQStackedWidget(nil)
	w.views.AddWidget(w.changes.page)
	w.views.AddWidget(w.history.page)
	w.bar = newRepoBar()
	w.bar.setRepositories(w.config.Repositories, "")
	w.makeMenus()
	w.makeToolBar()
	// The toolbar is in the window's own layout, as termite's is, not in a
	// toolbar area of the main window, and the progress bar is under it, the
	// width of the window.
	w.progress = newProgress()
	central := qtwidgets.NewQWidget(nil)
	layout := qtwidgets.NewQVBoxLayout(central)
	layout.SetContentsMargins(qtcore.QMargins{})
	layout.SetSpacing(0)
	layout.AddWidget(w.toolbar)
	layout.AddWidget(w.progress)
	layout.AddWidgetFull(w.views, 1, 0)
	w.SetCentralWidget(central)
	w.makeStatusBar()

	w.applyColours()
	w.applyCodeFont()
	w.connect()
	w.connectHistory()
	// Once joined up, so that the toolbar's option and the buttons follow.
	w.changes.force.SetChecked(w.config.ForcePush)
	w.showTitle()
	w.updateActions()
	return w
}

// CloseEvent saves the settings as the window closes.
func (w *Window) CloseEvent(event *qtgui.QCloseEvent) {
	w.saveSettings()
	w.Super().CloseEvent(event)
}

// Start shows the window with a repository: the one named by the argument if
// there is one, or else the one the current folder is in, or else the one last
// opened, or else none, until one is opened from the File menu.
func (w *Window) Start(argument string) {
	if w.config.Maximized {
		w.ShowMaximized()
	} else {
		w.Show()
	}
	// The sizes are taken as they stand only once the window has its own.
	setPanes(w.changes.sidebar, w.config.Sidebar)
	setPanes(w.changes.lists, w.config.Lists)
	setPanes(w.changes.editor, w.config.Editor)

	// The repository is looked for in the background, so that the window is
	// drawn at once.
	if argument != "" {
		w.openFolder(argument)
		return
	}
	cwd, cwdErr := os.Getwd()
	last := w.config.LastRepository
	w.findRepository(func() (*git.Repo, error) {
		if cwdErr == nil {
			if r, err := git.Open(cwd); err == nil {
				return r, nil
			}
		}
		if last == "" {
			return nil, nil
		}
		return git.Open(last)
	}, func(r *git.Repo, err error) {
		switch {
		case err != nil:
			w.say(fmt.Sprintf("%s could not be opened again: %s", last, firstLine(err.Error())))
		case r == nil:
			w.say("Open a repository from the File menu.")
		default:
			w.useRepository(r)
		}
	})
}

// findRepository looks for a repository in the background, with find, which
// touches nothing of Qt, and gives found what it gave, on the main thread,
// unless another repository has been asked for since, when it is dropped.
func (w *Window) findRepository(find func() (*git.Repo, error), found func(*git.Repo, error)) {
	w.opens++
	request := w.opens
	w.finding++
	w.beginWork()
	go func() {
		r, err := find()
		qute.Post(func() {
			w.endWork()
			w.finding--
			if request == w.opens {
				found(r, err)
			}
		})
	}()
}

// Activate brings the window to the front, as it is when the program is started
// again while it runs, and opens the repository the folder handed over is in,
// unless it is the one open. A folder named on the command line that is in no
// repository is told of; the folder the program was started in is ignored if it
// is in none, as on starting. The request's token is the desktop's leave to take
// the focus under Wayland, which is refused without it; Qt reads it from the
// environment when it asks for the focus, and then takes it out.
func (w *Window) Activate(r instance.Request) {
	if r.Token != "" {
		os.Setenv("XDG_ACTIVATION_TOKEN", r.Token)
	}
	w.SetWindowState(w.WindowState() &^ qtcore.WindowMinimized)
	w.Show()
	w.Raise()
	w.ActivateWindow()
	if r.Folder == "" {
		return
	}
	folder, named := r.Folder, r.Named
	w.findRepository(func() (*git.Repo, error) { return git.Open(folder) }, func(repo *git.Repo, err error) {
		switch {
		case err != nil:
			if named {
				w.failed("Open Repository", err.Error())
			}
		case w.repo != nil && repo.Root == w.repo.Root:
			// One chosen in the bar meanwhile was dropped for this.
			w.bar.setRepositories(w.config.Repositories, w.root())
		case w.cantOpen() != "":
			w.notOpened(repo)
		default:
			w.useRepository(repo)
		}
	})
}

// makeStatusBar makes the status bar, with its text at the left and a handle in
// its corner to drag the window bigger or smaller by. The text is in labels of
// its own, as a message shown by the bar itself would hide what is beside it.
func (w *Window) makeStatusBar() {
	bar := w.StatusBar()
	bar.SetSizeGripEnabled(true)
	w.where = qtwidgets.NewQLabel(nil)
	w.where.SetTextFormat(qtcore.PlainText)
	w.said = qtwidgets.NewQLabel(nil)
	w.said.SetTextFormat(qtcore.PlainText)
	// However long a message is, it does not hold the window open.
	setSizePolicy(w.said, qtwidgets.QSizePolicyIgnored, qtwidgets.QSizePolicyPreferred)
	fade(w.where)
	fade(w.said)
	bar.AddWidget(w.where)
	bar.AddWidgetFull(w.said, 1)
}

// statusOpacity is how opaque the status bar's text is.
const statusOpacity = 0.5

// fade makes a label of the status bar see-through. The label owns the effect.
func fade(label *qtwidgets.QLabel) {
	effect := qtwidgets.NewQGraphicsOpacityEffect(nil)
	effect.SetOpacity(statusOpacity)
	label.SetGraphicsEffect(effect)
}

// beginWork notes that a piece of work has gone into the background, which the
// progress bar shows, and endWork that one has come back, every time, whether what it
// gave is used or not, so that the two always pair.
func (w *Window) beginWork() {
	w.working++
	if w.working == 1 {
		w.progress.start()
	}
}

func (w *Window) endWork() {
	w.working--
	if w.working == 0 {
		w.progress.stop()
	}
}

// say shows the message in the status bar.
func (w *Window) say(message string) {
	w.said.SetText(message)
}

// makeToolBar makes the bar of large buttons under the menus, as apemail's: the
// menus' actions, but Push, whose action is that of the button beside the
// message too, and the dropdowns at the right.
func (w *Window) makeToolBar() {
	for a, shape := range map[*qtgui.QAction]iconShape{
		w.open: openShape, w.newBranchAction: newBranchShape, w.checkoutAction: checkoutShape, w.finishAction: finishShape,
		w.rescan: rescanShape, w.pull: pullShape, w.push: pushShape, w.pushButton: pushShape, w.showHistory: historyShape,
	} {
		a.SetIcon(toolIcon(shape))
	}
	// The buttons are named without the ellipsis of their menu items.
	w.open.SetIconText("Open")
	w.newBranchAction.SetIconText("New Branch")
	w.checkoutAction.SetIconText("Checkout")
	w.finishAction.SetIconText("Finish")
	w.showHistory.SetIconText("History")

	bar := &toolBar{}
	qtwidgets.NewQToolBarWithTitleWith(bar, "Buttons", nil)
	w.toolbar = bar.QToolBar
	w.toolbar.SetMovable(false)
	w.toolbar.SetToolButtonStyle(qtcore.ToolButtonTextUnderIcon)
	w.toolbar.SetIconSize(qtcore.QSize{Width: toolIconSize, Height: toolIconSize})
	// The buttons have no tooltips. Qt gives a button its action's name as one
	// whatever is set, so the toolbar takes the event that would show it.
	noTips := &tipFilter{}
	qtcore.NewQObjectWith(noTips, w.toolbar)
	for _, a := range []*qtgui.QAction{w.open, nil, w.newBranchAction, w.checkoutAction, w.finishAction, nil, w.rescan, nil, w.pull, w.pushButton, nil, w.showHistory} {
		if a == nil {
			w.toolbar.AddSeparator()
			continue
		}
		w.toolbar.QWidget.AddAction(a)
		button := w.toolbar.WidgetForAction(a)
		button.SetMinimumWidth(toolButtonWidth)
		button.InstallEventFilter(noTips)
	}
	// Push is split: its arrow opens a menu with an option to force the push,
	// ticked with the Force push checkbox. The menu is the button's own, so that
	// the Remote menu is left as it is.
	w.forceToggle = qtgui.NewQActionWithText("Force push", w)
	w.forceToggle.SetCheckable(true)
	w.forceToggle.OnToggled(w.changes.force.SetChecked)
	push := qtwidgets.QToolButtonCast(w.toolbar.WidgetForAction(w.pushButton))
	pushMenu := qtwidgets.NewQMenu(push)
	pushMenu.AddAction(w.forceToggle)
	push.SetMenu(pushMenu)
	push.SetPopupMode(qtwidgets.QToolButtonMenuButtonPopup)

	// The dropdowns take up the rest, at the right.
	w.toolbar.AddWidget(w.bar.widget)
}

// toolBar is the window's toolbar, in its layout rather than a toolbar area,
// as termite's is. Styles draw nothing for a toolbar outside a main window's
// areas, so it draws its own line along its bottom, in the text's colour so
// that it shows in every theme.
type toolBar struct {
	qtwidgets.QToolBarBase
}

// PaintEvent draws the toolbar, then its line along the bottom.
func (b *toolBar) PaintEvent(event *qtgui.QPaintEvent) {
	b.Super().PaintEvent(event)
	painter := qtgui.NewQPainterOn(b)
	defer painter.End()
	line := b.Palette().Color(qtgui.QPaletteWindowText)
	line.A = toolBarLine
	painter.FillRect(qtcore.QRect{Y: b.Height() - 1, Width: b.Width(), Height: 1}, line)
}

// toolBarLine is the opacity, out of 255, of the line along the toolbar's
// bottom, as termite's.
const toolBarLine = 60

// tipFilter takes the tooltip events of what it watches, so that no tooltip
// shows.
type tipFilter struct{ qtcore.QObjectBase }

// EventFilter takes tooltip events, and lets every other through.
func (f *tipFilter) EventFilter(watched *qtcore.QObject, event *qtcore.QEvent) bool {
	return event.Type() == qtcore.QEventToolTip || f.Super().EventFilter(watched, event)
}

// action adds an action of the window to a menu.
func (w *Window) action(menu *qtwidgets.QMenu, text, key string, triggered func()) *qtgui.QAction {
	a := qtgui.NewQActionWithText(text, w)
	if key != "" {
		a.SetShortcut(qtgui.NewQKeySequenceWithKey(key))
	}
	a.OnTriggered(func(bool) { triggered() })
	menu.AddAction(a)
	return a
}

// makeMenus makes the menu bar.
func (w *Window) makeMenus() {
	bar := w.MenuBar()

	file := bar.AddMenuTitle("&File")
	w.open = w.action(file, "&Open Repository…", "Ctrl+O", w.chooseRepository)
	w.action(file, "&Settings…", "Ctrl+,", w.showSettings)
	file.AddSeparator()
	w.action(file, "&Quit", "Ctrl+Q", func() { w.Close() })

	branch := bar.AddMenuTitle("&Branch")
	w.newBranchAction = w.action(branch, "&New Branch…", "Ctrl+N", w.newBranch)
	w.checkoutAction = w.action(branch, "&Checkout…", "Ctrl+B", w.checkoutBranch)
	w.finishAction = w.action(branch, "&Finish Branch…", "", w.finishBranch)
	rename := w.action(branch, "&Rename…", "", w.renameBranch)
	remove := w.action(branch, "&Delete…", "", w.deleteBranch)
	w.repoOnly = append(w.repoOnly, w.newBranchAction, w.checkoutAction, rename, remove)
	branch.AddSeparator()
	// Show History is the toolbar's History too: it shows the history in place
	// of the changes while it is ticked.
	w.showHistory = qtgui.NewQActionWithText("Show &History", w)
	w.showHistory.SetCheckable(true)
	w.showHistory.SetShortcut(qtgui.NewQKeySequenceWithKey("Ctrl+H"))
	w.showHistory.OnToggled(w.setHistoryShown)
	branch.AddAction(w.showHistory)
	branch.AddSeparator()
	w.repoOnly = append(w.repoOnly, w.action(branch, "&Merge…", "Ctrl+M", w.mergeBranch))
	w.abortMerge = w.action(branch, "&Abort Merge", "", w.doAbortMerge)
	branch.AddSeparator()
	w.continueRebase = w.action(branch, "C&ontinue Rebase", "", func() { w.rebaseStep("Continue Rebase", w.repo.ContinueRebase) })
	w.skipRebase = w.action(branch, "S&kip Commit", "", func() { w.rebaseStep("Skip Commit", w.repo.SkipRebase) })
	w.abortRebase = w.action(branch, "A&bort Rebase", "", w.doAbortRebase)
	branch.AddSeparator()
	w.discard = w.action(branch, "Discard &All Changes…", "Ctrl+Shift+D", w.discardChanges)

	commit := bar.AddMenuTitle("&Commit")
	w.rescan = w.action(commit, "&Rescan", "F5", w.rescanRepository)
	commit.AddSeparator()
	w.stageAll = w.action(commit, "&Stage All", "Ctrl+Shift+S", func() { w.stageChanges(w.status.Unstaged) })
	w.stageSelected = w.action(commit, "Stage Se&lected", "Ctrl+S", func() {
		w.stageChanges(selection(w.changes.unstaged, w.status.Unstaged))
	})
	w.unstageSelected = w.action(commit, "&Unstage Selected", "Ctrl+U", func() {
		w.unstageChanges(selection(w.changes.staged, w.status.Staged))
	})
	w.unstageAll = w.action(commit, "Unstage &All", "Ctrl+Shift+U", func() { w.unstageChanges(w.status.Staged) })
	commit.AddSeparator()
	w.commit = w.action(commit, "&Commit", "Ctrl+Return", w.commitChanges)
	w.uncommit = w.action(commit, "U&ncommit…", "Ctrl+Shift+Return", w.uncommitLast)
	commit.AddSeparator()
	w.quickFixAction = w.action(commit, "&Quick Fix…", "Ctrl+Shift+Q", w.askQuickFix)

	stash := bar.AddMenuTitle("&Stash")
	w.stashAction = w.action(stash, "Stash &Changes…", "Ctrl+Shift+Z", w.askStashChanges)
	w.applyStashAction = w.action(stash, "&Apply Stash…", "", func() { w.askApplyStash(false) })
	w.popStashAction = w.action(stash, "&Pop Stash…", "", func() { w.askApplyStash(true) })
	stash.AddSeparator()
	w.dropStashAction = w.action(stash, "&Drop Stash…", "", w.askDropStash)

	remote := bar.AddMenuTitle("&Remote")
	fetch := w.action(remote, "&Fetch", "Ctrl+Shift+F", func() { w.run("Fetch", w.repo.Fetch, nil) })
	w.pull = w.action(remote, "Pu&ll", "Ctrl+Shift+L", func() { w.run("Pull", w.repo.Pull, nil) })
	w.repoOnly = append(w.repoOnly, fetch, w.pull)
	w.push = w.action(remote, "&Push", "Ctrl+P", func() { w.pushBranch(false) })
	w.pushButton = qtgui.NewQActionWithText("Push", w)
	w.pushButton.OnTriggered(func(bool) { w.pushBranch(w.changes.force.IsChecked()) })
	w.forcePush = w.action(remote, "&Force Push…", "Ctrl+Shift+P", func() { w.pushBranch(true) })
	remote.AddSeparator()
	w.tagAction = w.action(remote, "&Tag Release…", "Ctrl+T", w.tagRelease)
	remote.AddSeparator()
	w.repoOnly = append(w.repoOnly,
		w.action(remote, "&Add Remote…", "", w.addRemote),
		w.action(remote, "&Rename Remote…", "", w.renameRemote),
		w.action(remote, "Change &URL…", "", w.changeRemoteURL),
		w.action(remote, "R&emove Remote…", "", w.removeRemote),
	)

	help := bar.AddMenuTitle("&Help")
	w.action(help, "&About", "Ctrl+I", func() { newAboutDialog(w, w.icon).Open() })
}

// connect joins the widgets of the changes to what they do.
func (w *Window) connect() {
	v := w.changes
	v.rescan.OnClicked(func(bool) { w.rescan.Trigger() })
	// Stage All stages everything listed, or unstages it all if it is all
	// staged.
	v.stage.OnClicked(func(bool) {
		if w.allStaged() {
			w.unstageAll.Trigger()
		} else {
			w.stageAll.Trigger()
		}
	})
	v.commit.OnClicked(func(bool) { w.commit.Trigger() })
	v.push.OnClicked(func(bool) { w.pushButton.Trigger() })
	v.force.OnToggled(func(on bool) {
		w.forceToggle.SetChecked(on)
		text := "Push"
		if on {
			text = "Force Push"
		}
		v.push.SetText(text)
		w.pushButton.SetIconText(text)
	})
	v.message.OnTextChanged(w.updateActions)
	w.bar.repos.OnActivated(w.chooseListedRepository)
	w.bar.branches.OnActivated(w.chooseBranch)

	v.unstaged.OnItemSelectionChanged(func() { w.selectionChanged(v.unstaged, v.staged) })
	v.staged.OnItemSelectionChanged(func() { w.selectionChanged(v.staged, v.unstaged) })
	v.unstaged.OnItemDoubleClicked(func(item *qtwidgets.QListWidgetItem) {
		if row := v.unstaged.Row(item); !w.busy && row < len(w.status.Unstaged) {
			w.stageChanges(w.status.Unstaged[row : row+1])
		}
	})
	v.staged.OnItemDoubleClicked(func(item *qtwidgets.QListWidgetItem) {
		if row := v.staged.Row(item); !w.busy && row < len(w.status.Staged) {
			w.unstageChanges(w.status.Staged[row : row+1])
		}
	})
	// Right-clicking a file chooses it, as Qt does, unless it is among those
	// chosen, and the menu acts on what is chosen.
	for _, list := range []*qtwidgets.QListWidget{v.unstaged, v.staged} {
		list.SetContextMenuPolicy(qtcore.CustomContextMenu)
		list.OnCustomContextMenuRequested(func(pos qtcore.QPoint) {
			if list.ItemAt(pos) == nil {
				return
			}
			menu := w.fileMenu(list)
			defer menu.DeleteLater()
			menu.ExecAt(list.Viewport().MapToGlobal(pos))
		})
	}
}

// fileMenu returns the menu of the files chosen in the list of unstaged or
// staged files: Stage, and Discard Changes… which asks first, for those
// unstaged, and Unstage for those staged. A file in conflict can't be put back
// as staged, as the index holds no one version of it.
func (w *Window) fileMenu(list *qtwidgets.QListWidget) *qtwidgets.QMenu {
	menu := qtwidgets.NewQMenu(w)
	add := func(text string, enabled bool, do func()) {
		a := menu.AddActionText(text)
		a.SetEnabled(enabled)
		a.OnTriggered(func(bool) { do() })
	}
	if list == w.changes.staged {
		chosen := selection(list, w.status.Staged)
		add("&Unstage", w.repo != nil && !w.busy && len(chosen) > 0, func() { w.unstageChanges(chosen) })
		return menu
	}
	chosen := selection(list, w.status.Unstaged)
	idle := w.repo != nil && !w.busy && len(chosen) > 0
	add("&Stage", idle, func() { w.stageChanges(chosen) })
	menu.AddSeparator()
	conflicted := slices.ContainsFunc(chosen, func(c git.Change) bool { return c.Code == git.Conflict })
	add("&Discard Changes…", idle && !conflicted, func() { w.askDiscardUnstaged(chosen) })
	return menu
}

// selectionChanged shows the diff of what was chosen in a list. Only one list
// has a selection at a time, so that it is clear which diff is shown.
func (w *Window) selectionChanged(list, other *qtwidgets.QListWidget) {
	v := w.changes
	if v.updating {
		return
	}
	if len(list.SelectedItems()) > 0 && len(other.SelectedItems()) > 0 {
		v.updating = true
		other.ClearSelection()
		v.updating = false
	}
	w.updateActions()
	w.showDiff()
}

// allStaged says whether everything changed is staged, when the stage button
// takes it all back out instead.
func (w *Window) allStaged() bool {
	return len(w.status.Unstaged) == 0 && len(w.status.Staged) > 0
}

// updateActions enables what can be done now, in the menus and buttons alike.
func (w *Window) updateActions() {
	v := w.changes
	idle := w.repo != nil && !w.busy
	for _, a := range w.repoOnly {
		a.SetEnabled(idle)
	}
	message := strings.TrimSpace(v.message.ToPlainText()) != ""
	w.open.SetEnabled(!w.busy)
	w.bar.repos.SetEnabled(!w.busy && len(w.bar.paths) > 0)
	w.bar.branches.SetEnabled(idle && w.bar.branches.Count() > 0)
	w.showHistory.SetEnabled(w.repo != nil)
	w.rescan.SetEnabled(idle)
	w.stageAll.SetEnabled(idle && len(w.status.Unstaged) > 0)
	w.stageSelected.SetEnabled(idle && len(v.unstaged.SelectedItems()) > 0)
	w.unstageSelected.SetEnabled(idle && len(v.staged.SelectedItems()) > 0)
	w.unstageAll.SetEnabled(idle && len(w.status.Staged) > 0)
	// A merge can be committed with nothing staged, when its result is the
	// same as the current branch.
	w.commit.SetEnabled(idle && message && (len(w.status.Staged) > 0 || w.status.Merging))
	w.push.SetEnabled(idle)
	w.pushButton.SetEnabled(idle)
	w.forcePush.SetEnabled(idle)
	w.abortMerge.SetEnabled(idle && w.status.Merging)
	// A rebase has its own way back, Abort Rebase.
	w.discard.SetEnabled(idle && !w.status.Rebasing && (w.status.HasChanges() || w.status.Merging))
	for _, a := range []*qtgui.QAction{w.continueRebase, w.skipRebase, w.abortRebase} {
		a.SetEnabled(idle && w.status.Rebasing)
	}
	// Stashes, quick fixes, uncommitting, finishing a branch and tagging a
	// release are only for outside a merge or rebase.
	settled := idle && !w.status.Merging && !w.status.Rebasing
	w.quickFixAction.SetEnabled(settled && w.quickFix.Head != "" && w.quickFix.Refused == "")
	w.uncommit.SetEnabled(settled && w.canUncommit)
	// A branch is finished with from any but the main one.
	main := git.MainBranch(w.localBranches)
	w.finishAction.SetEnabled(settled && main != "" && w.status.Branch != "" && w.status.Branch != main)
	w.tagAction.SetEnabled(settled && w.status.Branch != "")
	w.stashAction.SetEnabled(settled && w.status.HasChanges())
	for _, a := range []*qtgui.QAction{w.applyStashAction, w.popStashAction, w.dropStashAction} {
		a.SetEnabled(settled && w.stashes > 0)
	}

	v.rescan.SetEnabled(w.rescan.IsEnabled())
	// Stage All unstages instead when everything is staged.
	unstage := w.allStaged()
	if unstage {
		v.stage.SetEnabled(w.unstageAll.IsEnabled())
	} else {
		v.stage.SetEnabled(w.stageAll.IsEnabled())
	}
	if unstage != w.unstaging {
		w.unstaging = unstage
		text := stageText
		if unstage {
			text = unstageText
		}
		v.stage.SetText(text)
	}
	v.commit.SetEnabled(w.commit.IsEnabled())
	v.push.SetEnabled(w.pushButton.IsEnabled())
	v.force.SetEnabled(idle)
	w.forceToggle.SetEnabled(idle)
}

// showTitle shows the repository and branch in the title and the status bar.
func (w *Window) showTitle() {
	if w.repo == nil {
		w.SetWindowTitle("Delta")
		w.where.SetText("")
		return
	}
	s := w.status
	name := s.Branch
	if name == "" {
		name = "detached HEAD"
	}
	w.SetWindowTitle(fmt.Sprintf("%s (%s) — Delta", filepath.Base(w.repo.Root), name))
	where := name
	if s.Upstream != "" {
		where += fmt.Sprintf(" → %s  ↑%d ↓%d", s.Upstream, s.Ahead, s.Behind)
	}
	if s.Merging {
		where += "  (merging)"
	}
	switch {
	case s.Rebasing && s.Rebase.Steps > 0:
		where += fmt.Sprintf("  (rebasing %d of %d)", s.Rebase.Step, s.Rebase.Steps)
	case s.Rebasing:
		where += "  (rebasing)"
	}
	w.where.SetText(where)
}

// useRepository opens the repository found, in place of any that was open. Any
// still being looked for is dropped.
func (w *Window) useRepository(r *git.Repo) {
	w.opens++
	w.repo = r
	// It is remembered, to be opened again from the bar and on starting, and
	// saved at once.
	changed := w.config.Remember(r.Root)
	if changed || w.config.LastRepository != r.Root {
		w.config.LastRepository = r.Root
		w.saveSettings()
	}
	w.bar.setRepositories(w.config.Repositories, r.Root)
	w.bar.setBranches(nil, "")
	w.applyStatus(git.Status{})
	w.clearHistory()
	w.changes.message.Clear()
	w.mergeFilled = false
	w.stashes = 0
	w.quickFix = git.QuickFix{}
	w.canUncommit = false
	w.localBranches = nil
	w.chooseFirst = true
	w.say("Opened " + r.Root)
	w.rescanRepository()
}

// chooseRepository asks for a repository to open.
func (w *Window) chooseRepository() {
	// It starts beside the repository open, if there is one.
	start := ""
	if root := w.root(); root != "" {
		start = filepath.Dir(root)
	}
	dir := qtwidgets.QFileDialogGetExistingDirectoryFull(w, "Open Repository", start, qtwidgets.QFileDialogShowDirsOnly)
	if dir == "" {
		return
	}
	w.openFolder(dir)
}

// openFolder opens the repository that holds the folder, once it is found in
// the background, telling of it if there is none. A command started meanwhile
// keeps it from being opened, as what the command does next would go to it.
func (w *Window) openFolder(dir string) {
	w.findRepository(func() (*git.Repo, error) { return git.Open(dir) }, func(r *git.Repo, err error) {
		switch {
		case err != nil:
			w.failed("Open Repository", err.Error())
		case w.cantOpen() != "":
			w.notOpened(r)
		default:
			w.useRepository(r)
		}
	})
}

// root returns the top folder of the repository open, or nothing if none is.
func (w *Window) root() string {
	if w.repo == nil {
		return ""
	}
	return w.repo.Root
}

// cantOpen returns why a repository found can't be opened now, or nothing if it
// can: not while a command runs, as what it does next would go to it, nor while
// a dialog is open, as what is chosen in it is for the one open, which it would
// act on once answered.
func (w *Window) cantOpen() string {
	switch {
	case w.busy:
		return "a command is running"
	case qtwidgets.QApplicationActiveModalWidget() != nil:
		return "a dialog is open"
	}
	return ""
}

// notOpened says that a repository found was not opened, and why.
func (w *Window) notOpened(r *git.Repo) {
	w.say(r.Root + " was not opened, as " + w.cantOpen() + ".")
}

// chooseListedRepository opens the repository chosen in the bar, unless it is
// the one open, which drops any still being looked for, as it is the latest
// chosen. If it can't be, the one open is chosen again.
func (w *Window) chooseListedRepository(index int) {
	if index < 0 || index >= len(w.bar.paths) || w.busy {
		return
	}
	path := w.bar.paths[index]
	if w.repo != nil && path == w.repo.Root {
		w.opens++
		return
	}
	w.findRepository(func() (*git.Repo, error) { return git.Open(path) }, func(r *git.Repo, err error) {
		if err == nil && w.cantOpen() == "" {
			w.useRepository(r)
			return
		}
		w.bar.setRepositories(w.config.Repositories, w.root())
		if err != nil {
			w.failed("Open Repository", err.Error())
		} else {
			w.notOpened(r)
		}
	})
}

// chooseBranch checks out the branch chosen in the bar, unless it is the
// current one. Whatever happens, the rescan after it chooses the current one
// again.
func (w *Window) chooseBranch(index int) {
	if index < 0 || w.busy || w.repo == nil {
		return
	}
	if name := w.bar.branches.ItemText(index); name != w.status.Branch {
		w.checkout(name, false)
	}
}

// rescanRepository reads the status of the repository again, in the background.
func (w *Window) rescanRepository() {
	r := w.repo
	if r == nil {
		return
	}
	w.markHistoryStale()
	w.rescans++
	request := w.rescans
	w.beginWork()
	go func() {
		// Everything is read at once.
		snap := r.Snapshot()
		qute.Post(func() {
			w.endWork()
			if request != w.rescans || r != w.repo {
				return
			}
			w.applySnapshot(snap)
		})
	}()
}

// applySnapshot shows what a rescan read.
func (w *Window) applySnapshot(snap git.Snapshot) {
	if snap.Err != nil {
		w.say("Rescan failed: " + firstLine(snap.Err.Error()))
		// What was read of the last commits may no longer be so, and is not
		// acted on.
		w.quickFix = git.QuickFix{}
		w.canUncommit = false
		w.updateActions()
		return
	}
	s := snap.Status
	// The branches are listed in the bar, and stay as they were if they can't
	// be read, as do how many stashes there are.
	if snap.BranchErr == nil {
		w.bar.setBranches(snap.Local, s.Branch)
		w.localBranches = snap.Local
	}
	if snap.StashErr == nil {
		w.stashes = snap.Stashes
	}
	w.quickFix = snap.QuickFix
	w.canUncommit = snap.CanUncommit
	w.applyStatus(s)
	w.chooseFirstFile()
	// The message git prepared for a merge is offered once, and not again if it
	// is cleared.
	if !s.Merging {
		w.mergeFilled = false
	} else if !w.mergeFilled {
		w.mergeFilled = true
		if strings.TrimSpace(w.changes.message.ToPlainText()) == "" {
			w.changes.message.SetPlainText(snap.MergeMessage)
		}
	}
}

// chooseFirstFile chooses the first unstaged file, showing its diff, once the
// status of a repository just opened is read, unless a file has been chosen.
func (w *Window) chooseFirstFile() {
	if !w.chooseFirst {
		return
	}
	w.chooseFirst = false
	v := w.changes
	if v.unstaged.Count() > 0 && len(v.unstaged.SelectedItems())+len(v.staged.SelectedItems()) == 0 {
		v.unstaged.SetCurrentRow(0)
	}
}

// applyStatus shows the status.
func (w *Window) applyStatus(s git.Status) {
	v := w.changes
	old := w.status
	w.status = s
	v.setList(v.unstaged, old.Unstaged, s.Unstaged)
	v.setList(v.staged, old.Staged, s.Staged)
	v.unstagedLabel.SetText(fmt.Sprintf("Unstaged Changes (%d)", len(s.Unstaged)))
	v.stagedLabel.SetText(fmt.Sprintf("Staged Changes (%d)", len(s.Staged)))
	w.showTitle()
	w.updateActions()
	w.showDiff()
}

// showDiff shows, in the background, the diff of the file chosen in a list: the
// current one if it is among those selected, or else the first.
func (w *Window) showDiff() {
	v := w.changes
	list, changes, staged := v.unstaged, w.status.Unstaged, false
	if len(list.SelectedItems()) == 0 {
		list, changes, staged = v.staged, w.status.Staged, true
	}
	chosen := selection(list, changes)
	w.diffs++
	request := w.diffs
	if len(chosen) == 0 || w.repo == nil {
		v.diffLabel.SetText("Diff")
		v.diff.show("")
		return
	}
	change := chosen[0]
	if current := list.CurrentItem(); current != nil && current.IsSelected() {
		if row := list.Row(current); row < len(changes) {
			change = changes[row]
		}
	}
	side := "Unstaged"
	if staged {
		side = "Staged"
	}
	r := w.repo
	w.loadDiff(func() (string, error) { return r.Diff(change, staged) }, func() bool { return request == w.diffs },
		v.diffLabel, side+": "+change.Path, v.diff)
}

// loadDiff reads a diff with read, and parses it, in the background, so that the
// main thread only fills the view, and then shows it in the view under the label
// with the title, unless latest says by then that it is not the latest asked
// for. What went wrong is shown in its place.
func (w *Window) loadDiff(read func() (string, error), latest func() bool, label *qtwidgets.QLabel, title string, view *diffView) {
	w.beginWork()
	go func() {
		text, err := read()
		if err != nil {
			text = err.Error()
		}
		parsed := diff.Parse(text)
		qute.Post(func() {
			w.endWork()
			if !latest() {
				return
			}
			label.SetText(title)
			view.showParsed(text, parsed)
		})
	}()
}

// showSettings opens the settings dialog, without waiting for it.
func (w *Window) showSettings() {
	newSettingsDialog(w, func() settings.Settings { return w.config }, w.applySettings).Open()
}

// applySettings puts settings chosen into effect and saves them.
func (w *Window) applySettings(s settings.Settings) {
	themeChanged := s.Theme != w.config.Theme
	w.config = s
	if themeChanged {
		applyTheme(s.Theme)
	}
	// It is how many are read from the next read on.
	w.history.pageSize = s.HistoryPageSize
	// A lower limit drops those opened longest ago at once.
	if w.config.LimitRepositories() {
		w.bar.setRepositories(w.config.Repositories, w.root())
	}
	w.applyColours()
	w.applyCodeFont()
	w.saveSettings()
}

// applyColours gives the diffs, the circles of changed files and the progress
// bar the colours chosen, and paints again what shows them.
func (w *Window) applyColours() {
	c := w.config
	w.changes.diff.setColours(c.AddedColour, c.RemovedColour, c.HunkColour)
	w.history.diff.setColours(c.AddedColour, c.RemovedColour, c.HunkColour)
	changeColours = changeCodes(c.ChangeColours)
	w.progress.colour = c.ProgressColour
	for _, view := range []*qtwidgets.QListWidget{w.changes.unstaged, w.changes.staged, w.history.files} {
		view.Viewport().Update()
	}
	w.progress.Update()
}

// applyCodeFont gives the diffs and the commit message the font chosen.
func (w *Window) applyCodeFont() {
	font := codeFont(w.config.CodeFont, w.config.CodeFontSize)
	w.changes.diff.setCodeFont(font)
	w.history.diff.setCodeFont(font)
	w.changes.message.SetFont(font)
}

// saveSettings saves the settings with the window and panes as they are now.
func (w *Window) saveSettings() {
	geometry := w.NormalGeometry()
	if geometry.Width > 0 && geometry.Height > 0 {
		w.config.Width, w.config.Height = geometry.Width, geometry.Height
	}
	w.config.Maximized = w.IsMaximized()
	w.config.ForcePush = w.changes.force.IsChecked()
	if w.IsVisible() {
		w.config.Sidebar = panes(w.changes.sidebar)
		w.config.Lists = panes(w.changes.lists)
		w.config.Editor = panes(w.changes.editor)
		// Panes never shown have no sizes of their own yet.
		if w.history.sized {
			w.config.History = panes(w.history.split)
			w.config.HistoryDetail = panes(w.history.detail)
		}
	}
	if err := w.config.Save(w.path); err != nil {
		fmt.Fprintln(os.Stderr, "delta: the settings could not be saved:", err)
	}
}
