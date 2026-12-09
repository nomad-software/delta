package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nomad-software/delta/internal/settings"
	"github.com/nomad-software/qute/qtcore"
	"github.com/nomad-software/qute/qtwidgets"
)

// namedRepo is newRepo in a folder of the name.
func namedRepo(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.Rename(newRepo(t), dir); err != nil {
		t.Fatal(err)
	}
	// git names it by its real path, as where temporary folders are may be a
	// link.
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// repoNames returns the names the bar lists the repositories by.
func (w *testWindow) repoNames() []string {
	var names []string
	for i := range w.bar.repos.Count() {
		names = append(names, w.bar.repos.ItemText(i))
	}
	return names
}

// Each repository opened is remembered, and saved at once, once however often
// it is opened, starting in it included; the bar lists them by the names of
// their folders, in order, choosing the one open.
func TestRepositoriesRemembered(t *testing.T) {
	beta, alpha := namedRepo(t, "beta"), namedRepo(t, "Alpha")
	t.Chdir(beta)
	w := newTestWindow(t, "")
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	if got := settings.Load(w.path).Repositories; !slices.Equal(got, []string{beta}) {
		t.Fatalf("saved %q on starting in one", got)
	}
	on(func() {
		for _, dir := range []string{alpha, beta, filepath.Join(alpha, ".")} {
			if err := w.openRepository(dir); err != nil {
				t.Fatal(err)
			}
		}
		if names := w.repoNames(); !slices.Equal(names, []string{"Alpha", "beta"}) {
			t.Errorf("listed %q", names)
		}
		if w.bar.repos.CurrentText() != "Alpha" || !w.bar.repos.IsEnabled() {
			t.Errorf("chosen %q, enabled %v", w.bar.repos.CurrentText(), w.bar.repos.IsEnabled())
		}
	})
	if got := settings.Load(w.path).Repositories; !slices.Equal(got, []string{beta, alpha}) {
		t.Errorf("saved %q", got)
	}
	// A new window lists them before any is open.
	other := newTestWindowAt(t, alpha, w.path)
	on(func() {
		if names := other.repoNames(); !slices.Equal(names, []string{"Alpha", "beta"}) {
			t.Errorf("a new window listed %q", names)
		}
	})
}

// Folders of the same name are listed by it, in order of their whole paths,
// which are their tooltips.
func TestByFolder(t *testing.T) {
	got := byFolder([]string{"/z/delta", "/b/Zeta", "/a/delta", "/c/alpha"})
	if want := []string{"/c/alpha", "/a/delta", "/z/delta", "/b/Zeta"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

// Choosing a repository in the bar opens it; choosing one that is no longer
// there says so and keeps the one open chosen.
func TestChooseRepository(t *testing.T) {
	one, two := namedRepo(t, "one"), namedRepo(t, "two")
	w := newTestWindow(t, one)
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	on(func() {
		if err := w.openRepository(two); err != nil {
			t.Fatal(err)
		}
	})
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	// Each is looked for in the background.
	looked := func() bool { return w.finding == 0 }
	on(func() { w.bar.repos.EmitActivated(slices.Index(w.repoNames(), "one")) })
	waitFor(t, "the repository to be looked for", looked)
	on(func() {
		if w.repo.Root != one {
			t.Errorf("open %q", w.repo.Root)
		}
	})
	if err := os.RemoveAll(two); err != nil {
		t.Fatal(err)
	}
	on(func() { w.bar.repos.EmitActivated(slices.Index(w.repoNames(), "two")) })
	waitFor(t, "the repository to be looked for", looked)
	on(func() {
		if w.repo.Root != one || w.bar.repos.CurrentText() != "one" || len(w.failures) != 1 {
			t.Errorf("open %q, chosen %q, failures %q", w.repo.Root, w.bar.repos.CurrentText(), w.failures)
		}
	})
}

// Of repositories asked for one after another, before the first is found, only
// the last is opened, as is one opened at once while another is looked for.
func TestLatestRepositoryOpens(t *testing.T) {
	one, two, three := namedRepo(t, "one"), namedRepo(t, "two"), namedRepo(t, "three")
	w := newTestWindow(t, one)
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	on(func() {
		for _, dir := range []string{two, three} {
			if err := w.openRepository(dir); err != nil {
				t.Fatal(err)
			}
		}
		if err := w.openRepository(one); err != nil {
			t.Fatal(err)
		}
	})
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	opened := func() []string {
		var roots []string
		on(func() { roots = append(roots, w.repo.Root) })
		return roots
	}
	on(func() {
		w.bar.repos.EmitActivated(slices.Index(w.repoNames(), "two"))
		w.bar.repos.EmitActivated(slices.Index(w.repoNames(), "three"))
	})
	waitFor(t, "the repositories to be looked for", func() bool { return w.finding == 0 })
	if got := opened(); got[0] != three {
		t.Errorf("open %q, not the last asked for", got)
	}
	// One looked for is dropped once another is opened at once.
	on(func() {
		w.bar.repos.EmitActivated(slices.Index(w.repoNames(), "two"))
		if err := w.openRepository(one); err != nil {
			t.Fatal(err)
		}
	})
	waitFor(t, "the repository to be looked for", func() bool { return w.finding == 0 })
	if got := opened(); got[0] != one {
		t.Errorf("open %q, not the one opened since", got)
	}
}

// The bar lists the local branches in order, choosing the current one, and
// choosing another checks it out.
func TestChooseBranch(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "branch", "zebra")
	runGit(t, dir, "branch", "Apple")
	w := newTestWindow(t, dir)
	waitFor(t, "the branches", func() bool { return w.idleWith(0, 0) && w.bar.branches.Count() == 3 })
	on(func() {
		var names []string
		for i := range w.bar.branches.Count() {
			names = append(names, w.bar.branches.ItemText(i))
		}
		if !slices.Equal(names, []string{"Apple", "main", "zebra"}) || w.bar.branches.CurrentText() != "main" || !w.bar.branches.IsEnabled() {
			t.Errorf("listed %q, chosen %q", names, w.bar.branches.CurrentText())
		}
		w.bar.branches.EmitActivated(2)
	})
	waitFor(t, "the checkout", func() bool {
		return w.idleWith(0, 0) && w.status.Branch == "zebra" && w.bar.branches.CurrentText() == "zebra"
	})
	// On a detached HEAD, none is chosen.
	runGit(t, dir, "switch", "--detach", "main")
	on(w.rescanRepository)
	waitFor(t, "the detached HEAD", func() bool { return w.idleWith(0, 0) && w.bar.branches.CurrentIndex() == -1 })
}

// Before the first commit, git lists no branches, but the current one is.
func TestUnbornBranchListed(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "start")
	w := newTestWindow(t, dir)
	waitFor(t, "the branch", func() bool { return w.idleWith(0, 0) && w.bar.branches.CurrentText() == "start" })
}

// The dropdowns are the last of the toolbar, at the right, and centred on its
// height. Both are on show in a window of the default size, rather than in the
// toolbar's menu of what does not fit.
func TestRepoBarInToolbar(t *testing.T) {
	w := newTestWindow(t, namedRepo(t, "short"))
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	on(func() {
		actions := w.toolbar.Actions()
		if w.toolbar.WidgetForAction(actions[len(actions)-1]).Ptr() != w.bar.widget.Ptr() {
			t.Fatal("the dropdowns are not last")
		}
		history := w.toolbar.WidgetForAction(w.showHistory)
		for _, c := range []*qtwidgets.QComboBox{w.bar.repos, w.bar.branches} {
			if !c.IsVisible() {
				t.Errorf("%q is not on show", c.CurrentText())
				continue
			}
			x, y := mapPoint(c.AsQWidget(), w.toolbar.AsQWidget(), 0, c.Height()/2)
			if middle := w.toolbar.Height() / 2; y < middle-2 || y > middle+2 {
				t.Errorf("%q is centred at %d of %d", c.CurrentText(), y, w.toolbar.Height())
			}
			if x < history.X()+history.Width() {
				t.Errorf("%q is left of History", c.CurrentText())
			}
			if c.Width() != repoComboLeast {
				t.Errorf("%q is %d wide", c.CurrentText(), c.Width())
			}
		}
		if right, _ := mapPoint(w.bar.widget, w.toolbar.AsQWidget(), w.bar.widget.Width(), 0); w.toolbar.Width()-right > 16 {
			t.Errorf("the dropdowns end %d short of the right", w.toolbar.Width()-right)
		}
		if gap := w.bar.widget.Width() - (w.bar.branches.X() + w.bar.branches.Width()); gap != repoBarEnd {
			t.Errorf("the branches' dropdown ends %d short of the bar's end, not %d", gap, repoBarEnd)
		}
	})
}

// A dropdown grows with the names it lists, up to repoComboMost, and narrows
// where the toolbar has no room for it, down to repoComboLeast, before it
// leaves the toolbar.
func TestRepoComboWidth(t *testing.T) {
	long := namedRepo(t, strings.Repeat("long-name-", 10))
	w := newTestWindow(t, namedRepo(t, "short"))
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	width := func(window int) int {
		var got int
		on(func() {
			w.Resize(window, 700)
			w.toolbar.Layout().Activate()
			got = w.bar.repos.Width()
			if !w.bar.repos.IsVisible() {
				got = 0
			}
		})
		return got
	}
	if got := width(2000); got != repoComboLeast {
		t.Errorf("short names %d wide", got)
	}
	on(func() {
		if err := w.openRepository(long); err != nil {
			t.Fatal(err)
		}
	})
	if got := width(2000); got != repoComboMost {
		t.Errorf("a long name %d wide in a wide window", got)
	}
	if got := width(settings.Defaults().Width); got < repoComboLeast || got > repoComboMost {
		t.Errorf("a long name %d wide in a window of the default width", got)
	}
	// The room the dropdowns have is the window's beyond the buttons, which
	// stay where they are; they narrow while it is more than they need at the
	// least, and leave the toolbar once it is less.
	var buttons, least int
	on(func() {
		history := w.toolbar.WidgetForAction(w.showHistory)
		buttons = history.X() + history.Width()
		least = w.bar.widget.MinimumSizeHint().Width
	})
	if got := width(buttons + least + 80); got <= repoComboLeast || got >= repoComboMost {
		t.Errorf("a long name %d wide in a narrower window", got)
	}
	if got := width(buttons + least - 40); got != 0 {
		t.Errorf("%d wide in a narrow window, which has no room", got)
	}
}

// Started with no repository named, outside any, the one last opened is opened
// again; one inside a repository opens that instead; and one last opened that
// is gone is said to be, leaving none open.
func TestReopensLastRepository(t *testing.T) {
	last, here := namedRepo(t, "last"), namedRepo(t, "here")
	outside := t.TempDir()
	path := filepath.Join(t.TempDir(), "settings.json")
	first := newTestWindowAt(t, last, path)
	waitFor(t, "the status", func() bool { return first.idleWith(0, 0) })
	if got := settings.Load(path).LastRepository; got != last {
		t.Fatalf("saved %q as the last", got)
	}

	t.Chdir(outside)
	again := newTestWindowAt(t, "", path)
	on(func() {
		if again.repo == nil || again.repo.Root != last {
			t.Errorf("opened %v", again.repo)
		}
	})

	t.Chdir(here)
	inside := newTestWindowAt(t, "", path)
	on(func() {
		if inside.repo == nil || inside.repo.Root != here {
			t.Errorf("opened %v inside another", inside.repo)
		}
	})
	if got := settings.Load(path).LastRepository; got != here {
		t.Errorf("saved %q as the last", got)
	}

	if err := os.RemoveAll(here); err != nil {
		t.Fatal(err)
	}
	t.Chdir(outside)
	gone := newTestWindowAt(t, "", path)
	on(func() {
		if gone.repo != nil || !strings.Contains(gone.said.Text(), here) || len(gone.failures) != 0 {
			t.Errorf("opened %v, said %q, failures %q", gone.repo, gone.said.Text(), gone.failures)
		}
	})
}

// On opening a repository, its first unstaged file is chosen, showing its
// diff, but not on later rescans, nor a staged one.
func TestFirstUnstagedChosen(t *testing.T) {
	dir := newRepo(t)
	writeFile(t, dir, "file", "changed\n")
	writeFile(t, dir, "a-new-file", "new\n")
	w := newTestWindow(t, dir)
	waitFor(t, "the first file", func() bool {
		return w.idleWith(2, 0) && w.changes.unstaged.CurrentRow() == 0 && len(w.changes.unstaged.SelectedItems()) == 1
	})
	waitFor(t, "its diff", func() bool { return w.changes.diffLabel.Text() == "Unstaged: "+w.status.Unstaged[0].Path })
	on(func() {
		w.changes.unstaged.ClearSelection()
		w.rescanRepository()
	})
	waitFor(t, "the rescan", func() bool { return w.working == 0 })
	on(func() {
		if len(w.changes.unstaged.SelectedItems()) != 0 {
			t.Error("a rescan chose a file")
		}
	})

	staged := newRepo(t)
	writeFile(t, staged, "file", "changed\n")
	runGit(t, staged, "add", "file")
	on(func() {
		if err := w.openRepository(staged); err != nil {
			t.Fatal(err)
		}
	})
	waitFor(t, "the status", func() bool { return w.idleWith(0, 1) && w.working == 0 })
	on(func() {
		if len(w.changes.staged.SelectedItems()) != 0 || w.chooseFirst {
			t.Error("a staged file was chosen")
		}
	})
}

// The limit of repositories remembered is a setting: chosen in the dialog, and
// a lower one drops those opened longest ago at once, from the bar and the file.
func TestRepositoryLimitSetting(t *testing.T) {
	one, two, three := namedRepo(t, "one"), namedRepo(t, "two"), namedRepo(t, "three")
	w := newTestWindow(t, one)
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	on(func() {
		for _, dir := range []string{two, three} {
			if err := w.openRepository(dir); err != nil {
				t.Fatal(err)
			}
		}
		var got settings.Settings
		d := newSettingsDialog(nil, func() settings.Settings { return w.config }, func(s settings.Settings) { got = s })
		defer d.Delete()
		if d.repositoryLimit.Value() != settings.DefaultRepositoryLimit {
			t.Errorf("shows %d", d.repositoryLimit.Value())
		}
		d.repositoryLimit.SetValue(2)
		d.box.Button(qtwidgets.QDialogButtonBoxOk).Click()
		if got.RepositoryLimit != 2 {
			t.Fatalf("chose %d", got.RepositoryLimit)
		}
		w.applySettings(got)
		if names := w.repoNames(); !slices.Equal(names, []string{"three", "two"}) || w.bar.repos.CurrentText() != "three" {
			t.Errorf("listed %q, chosen %q", names, w.bar.repos.CurrentText())
		}
	})
	if got := settings.Load(w.path); got.RepositoryLimit != 2 || !slices.Equal(got.Repositories, []string{two, three}) {
		t.Errorf("saved %d, %q", got.RepositoryLimit, got.Repositories)
	}
}

// A rescan that changes a list keeps its current file, among several selected,
// so that the diff stays on it and the keys move on from it.
func TestRescanKeepsTheCurrentFile(t *testing.T) {
	dir := newRepo(t)
	for _, name := range []string{"a", "b", "c"} {
		writeFile(t, dir, name, name+"\n")
	}
	w := newTestWindow(t, dir)
	waitFor(t, "the files", func() bool { return w.idleWith(3, 0) })
	list := w.changes.unstaged
	on(func() {
		list.SetCurrentRowWith(0, qtcore.QItemSelectionModelClearAndSelect)
		list.SetCurrentRowWith(1, qtcore.QItemSelectionModelSelect)
		list.SetCurrentRowWith(2, qtcore.QItemSelectionModelSelect)
	})
	waitFor(t, "its diff", func() bool { return w.changes.diffLabel.Text() == "Unstaged: c" })
	writeFile(t, dir, "0", "new\n")
	on(w.rescanRepository)
	waitFor(t, "the new file", func() bool { return w.idleWith(4, 0) })
	on(func() {
		if row := list.CurrentRow(); row != 3 || len(list.SelectedItems()) != 3 || w.changes.diffLabel.Text() != "Unstaged: c" {
			t.Errorf("current row %d, %d selected, diff %q", row, len(list.SelectedItems()), w.changes.diffLabel.Text())
		}
	})
}

// Choosing the one open in the bar again, while another chosen is still being
// looked for, drops that one, as the one open is the latest chosen.
func TestBarChoiceOfTheOneOpenDropsAnother(t *testing.T) {
	one, two := namedRepo(t, "one"), namedRepo(t, "two")
	w := newTestWindow(t, two)
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	on(func() {
		if err := w.openRepository(one); err != nil {
			t.Fatal(err)
		}
	})
	waitFor(t, "the status", func() bool { return w.idleWith(0, 0) })
	on(func() {
		w.bar.repos.EmitActivated(slices.Index(w.repoNames(), "two"))
		w.bar.repos.EmitActivated(slices.Index(w.repoNames(), "one"))
	})
	waitFor(t, "the repository to be looked for", func() bool { return w.finding == 0 })
	on(func() {
		if w.repo.Root != one {
			t.Errorf("open %q, not the one chosen last", w.repo.Root)
		}
	})
}
