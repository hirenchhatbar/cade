package main

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.rockorager.dev/vaxis"
)

// binding is one shortcut: the keys that trigger it, what it does, and how it
// is shown. The tables below are the single source for key handling, the
// sidebar hints, the ? dialog and the empty-pane prompt.
type binding struct {
	keys  []string        // vaxis MatchString names; none = documentation only
	label string          // shown as [label]; "" folds into the previous binding's entry
	hint  string          // status bar hint text; "" keeps it out of the bar
	help  string          // ? dialog text
	idle  string          // empty-pane prompt text, if any
	show  func(*app) bool // hint only when true (nil = always)
	when  func(*app) bool // binding active only when true (nil = always)
	run   func(*app)
}

func hasPane(a *app) bool { return a.terms[a.active] != nil }
func noPane(a *app) bool  { return !hasPane(a) }

// sessionShown reports whether the pane's term is a Claude session, not the shell or editor.
func sessionShown(a *app) bool { return a.active != shellID && a.active != editorID }

var sidebarKeys = []binding{
	{label: "j/k", keys: []string{"j", "Down"}, hint: "move", help: "move down / up (also ↓/↑)",
		run: (*app).down},
	{keys: []string{"k", "Up"}, run: (*app).up},
	{label: "⇧↑/⇧↓", keys: []string{"Shift+Up"}, hint: "project", help: "previous / next project",
		run: (*app).prevProject},
	{keys: []string{"Shift+Down"}, run: (*app).nextProject},
	{label: "l/⏎", keys: []string{"Enter", "l"}, hint: "open", help: "open session (click works too; new one on a project row)",
		idle: "open selected session", run: (*app).open},
	{label: "n", keys: []string{"n"}, hint: "new session", help: "new session in this project", idle: "new session",
		run: (*app).newSession},
	{label: "/", keys: []string{"/"}, hint: "search", help: "fuzzy search projects and session titles",
		run: func(a *app) { a.search = &searching{} }},
	{label: "←/→", keys: []string{"Left"}, hint: "fold", help: "collapse / expand project (→ on a session opens it)",
		run: func(a *app) { a.foldSaved(true) }},
	{keys: []string{"Right"}, run: func(a *app) {
		if a.current().s >= 0 {
			a.open()
		} else {
			a.foldSaved(false)
		}
	}},
	{label: "␣", keys: []string{"space"}, hint: "toggle", help: "collapse ↔ expand the cursor's project, from any of its rows (F7 from the pane)",
		run: (*app).toggleFold},
	{label: "a", keys: []string{"a"}, hint: "add project", help: "add project (name, then directory; ⇥ opens a match)",
		run: (*app).openAdd},
	{label: "⇧PgUp/Dn", keys: []string{"Shift+Page_Up"}, hint: "reorder", help: "move project up / down",
		run: func(a *app) { a.moveSaved(-1) }},
	{keys: []string{"Shift+Page_Down"}, run: func(a *app) { a.moveSaved(1) }},
	{label: "r", keys: []string{"r"}, hint: "rename", help: "rename session (empty = Claude's title, ^T generates one) or project (empty = folder name)",
		run: (*app).openRename},
	{label: "c/C", keys: []string{"c"}, hint: "color", help: "color this project (name and tree lines), again turns it round the wheel / back to the theme's, kept",
		run: func(a *app) { a.recolor(func(p *project) { stepHue(p, a.projects, 1) }) }},
	{keys: []string{"C"}, run: func(a *app) { a.recolor(func(p *project) { p.Color = "" }) }},
	{label: "s/*", keys: []string{"s", "*"}, hint: "star", help: "star / unstar session; starred go first (click ★ too)",
		run: (*app).toggleStar},
	{label: "d/dd", keys: []string{"d"}, hint: "delete",
		help: "d: delete session from disk · dd: remove project from list (both ask)", run: (*app).pressD},
	{label: "g/G", keys: []string{"g", "Home"}, hint: "top/end", show: noPane, help: "top / end",
		run: func(a *app) { a.cursor = 0 }},
	{keys: []string{"G", "End"}, run: func(a *app) { a.cursor = len(a.rows()) - 1 }},
	{label: "⇥", keys: []string{"Tab"}, hint: "pane", show: hasPane, when: hasPane, help: "go to Claude pane",
		run: func(a *app) { a.setFocus(true) }},
	{label: "-/+", keys: []string{"-"}, hint: "width", help: "narrower / wider sidebar (or drag the line beside it), remembered",
		run: func(a *app) { a.stepSide(-1) }},
	{keys: []string{"+", "="}, run: func(a *app) { a.stepSide(1) }},
	{label: ",", keys: []string{","}, hint: "settings", help: "settings: theme, status bar and its height, sidebar side and width, shell, diff and editor size, editor command, edit config.yaml in $EDITOR; Factory tab: factory.yaml",
		run: func(a *app) { a.set = &settings{} }},
	{label: "?", keys: []string{"?"}, hint: "help", help: "this help", idle: "all shortcuts",
		run: func(a *app) { a.help = true }},
	{label: "q", keys: []string{"q", "Ctrl+c"}, hint: "quit", help: "quit (asks while the shell or editor runs)", run: (*app).askQuit},
	{label: "S", keys: []string{"S"}, hint: "status bar", help: "show / hide the status bar, remembered; its height in , settings",
		run: (*app).toggleBar},
}

// paneKeys apply while the Claude pane has focus; everything else goes to Claude.
// The keys up to the scroll keys (paneKeys[:14]) are checked first, in any focus state.
var paneKeys = []binding{
	{label: focusLbl, keys: []string{focusKey, focusAlt}, hint: "sidebar", help: "switch sidebar ↔ pane (also " + focusAlt + ")",
		when: hasPane, run: func(a *app) { a.setFocus(!a.inTerm) }},
	{label: shellKey, keys: []string{shellKey}, hint: "shell",
		help: "one shell for the app, started in the project's directory, split under the pane, sidebar too; again hides it",
		run:  (*app).toggleShell},
	{label: diffKey, keys: []string{diffKey}, hint: "git diff",
		help: "git diff of the session's project, split under it, sidebar too; again closes it; s: side by side ↔ unified; ^D/^U: half page",
		run:  (*app).openDiff},
	{label: editorKey, keys: []string{editorKey}, hint: "editor",
		help: "one editor for the app (editor.cmd in , settings), started in the project's directory, split under the pane in the shell's place, sidebar too; again hides it",
		run:  (*app).toggleEditor},
	{label: "F5/^Z", keys: []string{zoomKey}, hint: "zoom",
		help: "hide / show the sidebar (Ctrl+Z too, except in the shell), sidebar too", run: (*app).toggleZoom},
	{keys: []string{zoomAlt}, when: func(a *app) bool { return a.active != shellID }, run: (*app).toggleZoom},
	// the shell (next history) and editor (vim: completion) keep Ctrl+N
	{label: newLbl, keys: []string{newKey}, hint: "new",
		when: func(a *app) bool { return !a.inTerm || sessionShown(a) },
		help: "new session in the open session's project, else the cursor's, sidebar too; not in the shell or editor",
		run:  (*app).newHere},
	// the editor keeps Ctrl+F (vim: page down)
	{label: waitLbl, keys: []string{waitKey}, hint: "waiting", show: func(a *app) bool { return len(a.attn) > 0 },
		when: func(a *app) bool { return !a.inTerm || a.active != editorID },
		help: "focus next waiting session (◆), oldest first, sidebar too; not in the editor", run: (*app).focusWaiting},
	{label: "^⇥", keys: []string{"Ctrl+Tab"}, hint: "recent",
		help: "go to sidebar, cursor to the session opened before (cycles, latest first, kept across restarts), sidebar too",
		run:  toSidebar((*app).stepRecent)},
	{label: quitLbl, keys: []string{quitKey}, help: "quit Cade, sidebar too (asks while the shell or editor runs)", run: (*app).askQuit},
	{label: "^↑/^↓", keys: []string{"Ctrl+Up"}, hint: "row", help: "go to sidebar, cursor up / down, sidebar too",
		run: toSidebar((*app).up)},
	{keys: []string{"Ctrl+Down"}, run: toSidebar((*app).down)},
	{label: "^⇧↑/^⇧↓", keys: []string{"Ctrl+Shift+Up"}, hint: "project", help: "go to sidebar, previous / next project, sidebar too",
		run: toSidebar((*app).prevProject)},
	{keys: []string{"Ctrl+Shift+Down"}, run: toSidebar((*app).nextProject)},
	{label: "⌥↑/⌥↓", keys: []string{"Alt+Up"}, hint: "split focus", show: (*app).split, when: (*app).split,
		help: "with the diff, shell or editor split with the session: focus the session / the diff, shell or editor", run: (*app).focusUpper},
	{keys: []string{"Alt+Down"}, when: (*app).split, run: (*app).focusLower},
	{label: "⌥⇧←/→", keys: []string{"Alt+Shift+Left", "Alt+Shift+Up"}, hint: "resize", show: (*app).split, when: (*app).split,
		help: "move the split line: ← / ↑ grows the diff, shell or editor, → / ↓ shrinks it, saved to config.yaml; or drag the line",
		run:  func(a *app) { a.resizeSplit(1) }},
	{keys: []string{"Alt+Shift+Right", "Alt+Shift+Down"}, when: (*app).split, run: func(a *app) { a.resizeSplit(-1) }},
	{label: colsKey, keys: []string{colsKey}, hint: "side by side", show: (*app).lowerShown, when: (*app).lowerShown,
		help: fmt.Sprintf("diff, shell or editor beside ↔ under the session, remembered; under while the pane is under %d columns", 2*splitMinW+1),
		run:  (*app).toggleCols},
	{label: foldKey, keys: []string{foldKey}, hint: "fold", when: hasPane,
		help: "collapse ↔ expand the sidebar cursor's project, from the pane; the session keeps running and stays shown (␣ in the sidebar)",
		run:  (*app).toggleFold},
	{label: fullKey, keys: []string{fullKey}, hint: "full", show: (*app).lowerShown, when: (*app).lowerShown,
		help: "focused window fills the pane ↔ split: the session (diff, shell or editor stays open), or the diff, shell or editor (remembered); split sizes in , settings",
		run:  (*app).toggleFull},
	{label: renLbl, keys: []string{renKey}, hint: "rename",
		when: sessionShown,
		help: "rename this session (goes to the sidebar)", run: (*app).renameActive},
	// pane only: Claude's own Ctrl+D (exit) is given up; the shell and editor keep theirs
	{label: delLbl, keys: []string{delKey}, hint: "delete",
		when: sessionShown,
		help: "delete this session from disk (asks)", run: (*app).confirmActive},
	{label: "⇧PgUp/Dn", keys: []string{"Page_Up", "Shift+Page_Up"}, hint: "scroll", help: "scroll back / forward (PgUp/PgDn too)",
		when: hasScrollback, run: func(a *app) { a.pageScroll(1) }},
	{keys: []string{"Page_Down", "Shift+Page_Down"}, when: hasScrollback, run: func(a *app) { a.pageScroll(-1) }},
	{label: "wheel", help: "scroll; or drag the scrollbar"},
	{label: "drag", help: "select text, 2×click word, 3×click line → copied"},
	{label: "other keys", help: "sent to Claude as-is"},
}

func hasScrollback(a *app) bool {
	t := a.terms[a.active]
	if t == nil {
		return false
	}
	_, m := t.ScrollInfo()
	return m > 0
}

// match returns the active binding for k, or nil.
func (a *app) match(bs []binding, k vaxis.Key) *binding {
	var loose *binding
	for i := range bs {
		b := &bs[i]
		if b.run == nil || b.when != nil && !b.when(a) || !slices.ContainsFunc(b.keys, k.MatchString) {
			continue
		}
		// Shift+/ also matches "/" in vaxis; the binding for the typed text ("?") wins
		if k.Text == "" || slices.Contains(b.keys, k.Text) {
			return b
		}
		if loose == nil {
			loose = b
		}
	}
	return loose
}

// key routes a key press; it reports whether cade should quit.
func (a *app) key(k vaxis.Key) bool {
	release := k.EventType == vaxis.EventRelease
	// pasted text is never a shortcut
	paste := k.EventType == vaxis.EventPaste
	// the dialog is drawn over everything, so it takes keys before the diff and the pane
	if a.confirm != nil {
		if !release && !paste {
			a.confirmKey(k)
		}
		return a.quit
	}
	if a.diffFocused() {
		if !release {
			a.diffKey(k)
		}
		return a.quit
	}
	if paste && a.inTerm && hasPane(a) {
		a.terms[a.active].Update(k)
		return false
	}
	// prompts and help keep Esc for cancel
	if b := a.match(paneKeys[:14], k); b != nil && !paste && (a.inTerm || !a.help && a.input == nil && a.rename == nil && a.search == nil && a.set == nil) {
		if !release {
			b.run(a)
		}
		return a.quit
	}
	if a.inTerm && hasPane(a) {
		if b := a.match(paneKeys, k); b != nil {
			if !release { // releases are swallowed too, so Claude never sees half a key
				b.run(a)
			}
			return false
		}
		a.terms[a.active].Update(k)
		return false
	}
	switch {
	case release:
	case a.help:
		a.help = false // any key closes it
	case a.input != nil:
		a.promptKey(k)
	case a.rename != nil:
		a.renameKey(k)
	case a.search != nil:
		a.searchKey(k)
	case a.set != nil:
		a.settingsKey(k)
	default:
		if !k.MatchString("d") {
			a.dWait = false
		}
		if b := a.match(sidebarKeys, k); b != nil && !paste {
			b.run(a)
		}
	}
	return a.quit
}

func (a *app) down()        { a.cursor = min(a.cursor+1, len(a.rows())-1) }
func (a *app) up()          { a.cursor = max(a.cursor-1, 0) }
func (a *app) prevProject() { a.cursor = a.header(-1) }
func (a *app) nextProject() { a.cursor = a.header(1) }

// toSidebar focuses the sidebar before move, so every sidebar key works next.
func toSidebar(move func(*app)) func(*app) {
	return func(a *app) { a.setFocus(false); move(a) }
}

// pageScroll scrolls the pane one page back (dir>0) or forward (dir<0).
func (a *app) pageScroll(dir int) {
	t := a.terms[a.active]
	off, _ := t.ScrollInfo()
	_, h := a.paneSize()
	t.ScrollTo(off + dir*max(1, h-1))
}

func (a *app) newSession() { a.newSessionIn(a.current().p) }

// newSessionIn starts a new session in project p.
// newHere starts a new session in the open session's project, else the cursor's.
func (a *app) newHere() { a.newSessionIn(slices.Index(a.projects, a.diffDir())) }

func (a *app) newSessionIn(p int) {
	a.projects[p].Collapsed = false
	a.cursor = slices.Index(a.rows(), row{p, rowNew})
	a.open()
}

func (a *app) foldSaved(collapse bool) {
	if a.fold(collapse) {
		a.save()
	}
}

func (a *app) toggleFold() {
	a.toggle()
	a.save()
}

func (a *app) moveSaved(dir int) {
	if a.move(dir) {
		a.save()
	}
}

func (a *app) toggleBar() {
	a.st.HideBar = !a.st.HideBar
	a.saveState()
}

// stepBar changes statusBar.height by dir rows, 0 (auto) to barMax, saving it to config.yaml.
func (a *app) stepBar(dir int) {
	v := min(max(a.cfg.StatusBar.Height+dir, 0), barMax)
	if err := saveConfig(configPath(), v, "statusBar", "height"); err != nil {
		a.fail("save failed: ", err)
		return
	}
	a.cfg.StatusBar.Height = v
}

func (a *app) toggleSide() {
	a.st.SidebarRight = !a.st.SidebarRight
	a.saveState()
}

// pressD waits ddWindow for a second d: d alone deletes a session, dd removes a project.
func (a *app) pressD() {
	if a.dWait {
		a.dWait = false
		a.confirmProject()
		return
	}
	a.dWait = true
	a.dSeq++
	seq := a.dSeq
	time.AfterFunc(ddWindow, func() { a.vx.PostEvent(dTimeout{seq}) })
}

// mouse routes a mouse event to the pane scrollbar, the sidebar or the Claude pane.
func (a *app) mouse(ev vaxis.Mouse) {
	a.mouseSeq++
	run := a.edgeRun
	a.edgeRun = 0
	w, h := a.screen()
	if ev.Button == vaxis.MouseLeftButton && (a.resizing || ev.EventType == vaxis.EventPress && a.sideShown() && ev.Col == a.sepX(w) && ev.Row < h) {
		a.resizing = ev.EventType != vaxis.EventRelease
		sw := ev.Col // the separator follows the pointer
		if a.st.SidebarRight {
			sw = w - ev.Col - 1
		}
		a.st.SidebarW = clampSide(sw, w)
		if !a.resizing {
			a.saveState()
		}
		return
	}
	if ev.Button == vaxis.MouseLeftButton && (a.dragging || ev.EventType == vaxis.EventPress && a.onSplitLine(ev.Col, ev.Row, w, h)) {
		a.dragging = ev.EventType != vaxis.EventRelease
		a.dragSplit(ev.Col, ev.Row, w, h)
		return
	}
	tap := ev.Button == vaxis.MouseLeftButton && ev.EventType == vaxis.EventPress
	if a.mobile && tap && ev.Row == h { // the status bar's first row: the tap targets
		if t := a.tapAt(ev.Col, w); t != nil {
			t.run(a)
		}
		return
	}
	if a.confirm != nil { // the dialog is drawn over everything; nothing under it takes the mouse
		return
	}
	if ev.Row >= h { // the status bar: only a drag that started above it goes on, held to the row below the panes
		if a.grab == "" {
			return
		}
		ev.Row = h
	}
	p := a.paneTermAt(ev.Col, ev.Row, w, h)
	t := a.terms[p.key]
	drag := ev.Button == vaxis.MouseLeftButton && ev.EventType != vaxis.EventRelease
	switch { // the pane a left press lands in keeps the drag until release, even past its edge
	case ev.Button == vaxis.MouseLeftButton && ev.EventType == vaxis.EventPress:
		a.grab = p.key
	case ev.EventType == vaxis.EventRelease:
		a.grab = ""
	}
	a.hover = noBar
	x, end := a.paneSpan(w)
	switch {
	case a.sheet() && tap && ev.Row == 0: // ✕ on the title bar
		if hasPane(a) {
			a.setFocus(true)
		}
	case a.sheet():
		a.sidebarMouse(ev, drag)
	case a.mobile && tap && ev.Row == 0: // the pane's title bar
		if a.diff != nil {
			a.diff.focus = false
		}
		a.setFocus(false)
	case p.key == diffID && ev.Col >= p.x && ev.Col < p.x+p.w:
		ev.Col, ev.Row = ev.Col-p.x, ev.Row-p.y
		a.diffMouse(ev)
	case t != nil && ev.Col >= p.x+p.w-barW && ev.Col < p.x+p.w: // pane scrollbar
		a.hover = paneBar
		if drag {
			if !a.inTerm {
				a.setFocus(true)
			}
			_, m := t.ScrollInfo()
			t.ScrollTo(offsetAt(ev.Row-p.y, p.h, m))
		} else {
			t.Update(ev) // wheel over the bar still scrolls
		}
	case ev.Col < x || ev.Col >= end:
		ev.Col -= a.sideX(w)
		a.sidebarMouse(ev, drag)
	case t != nil:
		steps := 1 // each motion past an edge scrolls the pane one row
		if drag && ev.EventType == vaxis.EventMotion && (ev.Row < p.y || ev.Row >= p.y+p.h) {
			seq, held := a.mouseSeq, ev // held past the top or bottom edge: repeat it so the pane keeps scrolling
			time.AfterFunc(edgeRepeat, func() { a.vx.PostEvent(edgeTick{held, seq}) })
			// speed up the longer it is held: the edge below a pane is often the status bar, so distance can't tell
			a.edgeRun = run + 1
			steps = min(1+run/edgeAccel, edgeMax)
		}
		ev.Col, ev.Row = ev.Col-p.x, ev.Row-p.y
		for range steps {
			a.paneMouse(t, ev)
		}
	}
}

// tapTarget is a status bar tap target under --mobile, shown there in place of the key hints.
type tapTarget struct {
	label string
	run   func(*app)
}

// taps are the status bar's tap targets under --mobile for what is on screen.
func (a *app) taps() []tapTarget {
	switch {
	case a.confirm != nil:
		return []tapTarget{{"[y] yes", func(a *app) { a.answer(true) }}, {"[n] no", func(a *app) { a.answer(false) }}}
	case a.help, a.input != nil, a.rename != nil, a.set != nil, a.search != nil:
		return nil // their keys need a keyboard
	}
	ts := []tapTarget{{"[new]", (*app).newHere}, {"[diff]", (*app).openDiff}, {"[shell]", (*app).toggleShell}}
	switch {
	case a.sheet() && a.current().s >= 0:
		ts = append(ts, tapTarget{"[del]", (*app).confirmSession})
	case !a.sheet() && hasPane(a) && sessionShown(a):
		ts = append(ts, tapTarget{"[del]", (*app).confirmActive})
	}
	// no confirm: on a phone, quit is a deliberate tap (a running shell or editor closes)
	return append(ts, tapTarget{"[quit]", func(a *app) { a.quit = true }})
}

// tapAt is the tap target at col of a status bar w wide, where drawBar puts
// them right-aligned with one space margin.
// shortcut: assumes the targets fit the bar's first row; if a phone narrower than them shows up, hit-test the wrapped rows.
func (a *app) tapAt(col, w int) *tapTarget {
	ts := a.taps()
	x := w - 1
	for _, t := range ts {
		x -= runeLen(t.label) + 2
	}
	x += 2 // no gap before the first
	for i := range ts {
		n := runeLen(ts[i].label)
		if col >= x && col < x+n {
			return &ts[i]
		}
		x += n + 2
	}
	return nil
}

// paneTermAt is the pane term at col, row of a screen w × h, its title bar
// included, or the one a left drag started in, so a selection can't jump to the other term.
func (a *app) paneTermAt(col, row, w, h int) paneTerm {
	ps := a.paneTerms(w, h)
	for _, p := range ps {
		if p.key == a.grab || a.grab == "" && row < p.y+p.h && col < p.x+p.w {
			return p
		}
	}
	return ps[len(ps)-1]
}

func (a *app) sidebarMouse(ev vaxis.Mouse, drag bool) {
	if a.search != nil { // the tree is hidden behind the hits
		return
	}
	rows := a.rows()
	line := ev.Row - titleH
	m := a.maxTop()
	onBar := m > 0 && ev.Col == a.sideW()-1 && line >= 0 && line < a.visible
	if onBar {
		a.hover = sideBar
	}
	switch {
	case ev.Button == vaxis.MouseWheelUp:
		a.scroll(a.top - 3)
	case ev.Button == vaxis.MouseWheelDown:
		a.scroll(a.top + 3)
	case onBar && drag: // tree scrollbar
		if a.inTerm {
			a.setFocus(false)
		}
		a.scroll(m - offsetAt(line, a.visible, m))
	case ev.Button == vaxis.MouseLeftButton && ev.EventType == vaxis.EventPress && a.rowAt(line) >= 0:
		a.cursor = a.rowAt(line)
		if rows[a.cursor].s >= 0 && ev.Col >= starX && ev.Col < starX+2 {
			a.toggleStar()
		} else if s := rows[a.cursor].s; s >= 0 || s == rowNew && ev.Col >= starX && ev.Col < starX+runeLen(newRowLbl) {
			a.open() // the new-session row starts one only on its label, not its blank rest
		}
	}
}

func (a *app) paneMouse(t pane, ev vaxis.Mouse) {
	if ev.EventType == vaxis.EventPress {
		a.selSeq++
		if !a.inTerm && a.diff == nil { // a click beside the diff only selects
			a.setFocus(true)
		}
	}
	t.Update(ev)
	// cade captures the mouse, so the host terminal's copy-on-select can't run; do it here.
	if ev.Button == vaxis.MouseLeftButton && ev.EventType == vaxis.EventRelease && t.HasSelection() {
		a.copySel(t, t.Selection())
	}
}

// copySel copies the selection s of t and clears it a moment later.
func (a *app) copySel(t pane, s string) {
	a.vx.ClipboardPush(trimCopy(s))
	clear := clearSel{t, a.selSeq}
	time.AfterFunc(selLinger, func() { a.vx.PostEvent(clear) })
}

// trimCopy drops trailing spaces from every line and the leading spaces all
// non-blank lines share, so relative indentation survives.
func trimCopy(s string) string {
	lines := strings.Split(s, "\n")
	indent := -1
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
		if lines[i] == "" {
			continue
		}
		n := len(lines[i]) - len(strings.TrimLeft(lines[i], " "))
		if indent < 0 || n < indent {
			indent = n
		}
	}
	for i, l := range lines {
		if l != "" {
			lines[i] = l[indent:]
		}
	}
	return strings.Join(lines, "\n")
}

const confirmHint = "[y/⏎] yes  [n/Esc] no"

func (a *app) confirmKey(k vaxis.Key) {
	switch {
	case k.MatchString("y"), k.MatchString("Enter"):
		a.answer(true)
	case k.MatchString("n"), k.MatchString("Escape"):
		a.answer(false)
	}
}

// answer closes the yes/no dialog, running its yes on yes.
func (a *app) answer(yes bool) {
	run := a.confirm.yes
	a.confirm = nil
	if yes {
		run()
	}
}

// askQuit quits, first asking when the shell or editor runs, since quitting
// closes them; Claude sessions keep running in the session server.
func (a *app) askQuit() {
	var rows [][2]string
	for _, o := range [][2]string{{shellID, "Shell"}, {editorID, "Editor"}} {
		if a.terms[o[0]] != nil {
			rows = append(rows, [2]string{o[1], "running"})
		}
	}
	if len(rows) == 0 || !a.confirmQuit() {
		a.quit = true
		return
	}
	note := "Closes them; Claude sessions keep running and show again when Cade starts."
	if a.terms[editorID] != nil {
		note = "Closes them, the editor without saving; Claude sessions keep running and show again when Cade starts."
	}
	a.confirm = &confirmation{
		title: "QUIT CADE",
		rows:  rows,
		note:  note,
		yes:   func() { a.quit = true },
	}
}

// confirmSession asks to delete the session under the cursor from disk.
func (a *app) confirmSession() {
	cur := a.current()
	if cur.s < 0 {
		return
	}
	p := a.projects[cur.p]
	s := p.sessions[cur.s]
	file := filepath.Join(projectDir(a.root(p), p.Dir), s.ID+".jsonl")
	rows := [][2]string{{"Session", s.Title}, {"ID", s.ID}, {"Project", p.Name + "  " + a.short(p.Dir)}, {"File", a.short(file)}}
	if st, err := os.Stat(file); err == nil {
		rows = append(rows, [2]string{"Modified", st.ModTime().Format("2006-01-02 15:04")})
	}
	if a.terms[s.ID] != nil {
		rows = append(rows, [2]string{"Status", "running, Claude in it will be closed"})
	}
	a.confirm = &confirmation{
		title:  "DELETE SESSION",
		rows:   rows,
		note:   "Deletes the transcript from disk. Can't undo.",
		danger: true,
		yes:    func() { a.deleteSession(p, s.ID) },
	}
}

// confirmActive asks to delete the session in the pane, like d on its sidebar row.
func (a *app) confirmActive() {
	if a.cursorToActive() {
		a.confirmSession()
	}
}

// renameActive opens the rename dialog for the pane's session; the dialog
// takes keys only while the sidebar has focus.
func (a *app) renameActive() {
	if a.cursorToActive() {
		a.setFocus(false)
		a.openRename()
	}
}

// cursorToActive puts the sidebar cursor on the pane's session and reports
// whether it got there, so callers never fall through to another row.
func (a *app) cursorToActive() bool {
	p := a.diffDir()
	p.Collapsed = false
	a.restore(rowKey{dir: p.Dir, id: a.active})
	c := a.current()
	return c.s >= 0 && a.projects[c.p].sessions[c.s].ID == a.active
}

// confirmProject asks to remove the cursor's project from cade's list.
func (a *app) confirmProject() {
	if len(a.projects) == 1 {
		a.notify(toastWarn, "Can't remove the last project")
		return
	}
	p := a.projects[a.current().p]
	running := 0
	for _, s := range p.sessions {
		if a.terms[s.ID] != nil {
			running++
		}
	}
	sessions := fmt.Sprint(len(p.sessions))
	if running > 0 {
		sessions += fmt.Sprintf(" (%d running, will be closed)", running)
	}
	a.confirm = &confirmation{
		title: "REMOVE PROJECT",
		rows:  [][2]string{{"Project", p.Name}, {"Dir", a.short(p.Dir)}, {"Sessions", sessions}},
		note:  "Only leaves Cade's list; folder and Claude sessions are kept.",
		yes:   func() { a.removeProject(p) },
	}
}

// openAdd opens the add-project dialog on the name, the directory prefilled with cade's own.
func (a *app) openAdd() {
	a.input = &prompt{dir: strings.TrimSuffix(a.short(a.cwd), "/") + "/"}
}

// split cuts the typed directory into the parent being listed and the query after the last /.
func (in *prompt) split() (parent, query string) {
	i := strings.LastIndex(in.dir, "/")
	return in.dir[:i+1], in.dir[i+1:]
}

// matches lists the typed parent's subdirectories that fuzzy-match the query, best first.
// The listing is cached until the parent changes.
func (a *app) matches() []fuzzyMatch[string] {
	in := a.input
	parent, query := in.split()
	if in.subs == nil || in.listed != parent {
		dir := parent
		if strings.HasPrefix(dir, "~/") {
			dir = filepath.Join(a.home, dir[2:])
		}
		in.subs, in.listed = subdirs(cmp.Or(dir, "."), in.hidden), parent
	}
	return fuzzyFilter(query, in.subs, func(s string) string { return s })
}

// promptKey edits the add-project dialog; drawAdd renders it.
func (a *app) promptKey(k vaxis.Key) {
	in := a.input
	field := &in.name
	ms := a.matches()
	in.sel = max(min(in.sel, len(ms)-1), 0)
	dirStep := in.step == 1
	if dirStep {
		field = &in.dir
	}
	switch {
	case k.MatchString("Escape"):
		a.input = nil
	case !dirStep && (k.MatchString("Enter") || k.MatchString("Tab") || k.MatchString("Down")):
		in.step = 1
	case dirStep && (k.MatchString("Shift+Tab") || in.sel == 0 && k.MatchString("Up")):
		in.step = 0
	case dirStep && (k.MatchString("Down") || k.MatchString("Ctrl+n")):
		in.sel = max(min(in.sel+1, len(ms)-1), 0)
	case dirStep && (k.MatchString("Up") || k.MatchString("Ctrl+p")):
		in.sel = max(in.sel-1, 0)
	case dirStep && k.MatchString("Tab"):
		if len(ms) > 0 {
			parent, _ := in.split()
			in.dir, in.sel, in.err = parent+ms[in.sel].item+"/", 0, ""
		}
	case dirStep && k.MatchString("Alt+h"):
		in.hidden, in.subs, in.sel = !in.hidden, nil, 0
	case k.MatchString("Enter"):
		path := in.dir
		if parent, query := in.split(); query != "" && len(ms) > 0 {
			path = parent + ms[in.sel].item // a partly typed name means the highlighted match
		}
		dir, err := expandDir(path, a.home)
		if err == nil && slices.ContainsFunc(a.projects, func(p *project) bool { return p.Dir == dir }) {
			err = fmt.Errorf("already added")
		}
		if err != nil {
			in.err = err.Error()
			return
		}
		a.projects = append(a.projects, &project{Name: projectName(in.name, dir), Dir: dir})
		a.input = nil
		a.save()
		a.refresh()
		a.cursor = slices.Index(a.rows(), row{len(a.projects) - 1, rowHeader})
	case typeKey(field, k):
		in.err, in.sel = "", 0
	}
}

// typeKey applies a backspace or typed text to field; it reports whether k was one.
func typeKey(field *string, k vaxis.Key) bool {
	switch {
	case k.MatchString("BackSpace"):
		if r := []rune(*field); len(r) > 0 {
			*field = string(r[:len(r)-1])
		}
	case k.Text != "" && k.Modifiers&(vaxis.ModCtrl|vaxis.ModAlt|vaxis.ModSuper) == 0:
		*field += k.Text
	default:
		return false
	}
	return true
}

// savedSession returns the cursor's session once Claude has written it to disk;
// renaming and starring a session that may never be saved is refused.
func (a *app) savedSession() (*project, session, bool) {
	cur := a.current()
	if cur.s < 0 {
		return nil, session{}, false
	}
	p := a.projects[cur.p]
	s := p.sessions[cur.s]
	if _, err := os.Stat(filepath.Join(projectDir(a.root(p), p.Dir), s.ID+".jsonl")); err != nil {
		a.notify(toastNotice, "Session not saved by Claude yet")
		return nil, session{}, false
	}
	return p, s, true
}

// openRename opens the rename dialog for the cursor's project or session.
func (a *app) openRename() {
	if cur := a.current(); cur.s == rowHeader {
		p := a.projects[cur.p]
		a.rename = &renaming{p: p, title: p.Name}
	} else if p, s, ok := a.savedSession(); ok {
		a.rename = &renaming{p: p, id: s.ID, title: s.Title}
	}
}

// renameKey edits the rename dialog; drawRename renders it.
func (a *app) renameKey(k vaxis.Key) {
	rn := a.rename
	switch {
	case k.MatchString("Escape"):
		a.rename = nil
	case k.MatchString("Enter"):
		a.rename = nil
		switch t := strings.TrimSpace(rn.title); {
		case rn.id == "":
			rn.p.Name = projectName(t, rn.p.Dir)
		case t == "":
			delete(rn.p.Titles, rn.id)
		default:
			if rn.p.Titles == nil {
				rn.p.Titles = map[string]string{}
			}
			rn.p.Titles[rn.id] = t
		}
		a.save()
		a.refresh()
	case k.MatchString("Ctrl+t"):
		if rn.id != "" {
			a.genTitle()
		}
	default:
		typeKey(&rn.title, k)
	}
}

// titlePrompt asks for a sidebar title; the session's first prompts follow it.
const titlePrompt = "Write a short title (at most 6 words) for a coding session that started with the prompts below. Reply with the title only, no quotes or punctuation at the end.\n\n"

// titleEvent carries a title generated for session id back to the event loop.
type titleEvent struct {
	id, title string
	err       error
}

// genTitle asks the project's account, in the background, for a title made
// from the session's first prompts; showTitle puts it in the rename dialog.
func (a *app) genTitle() {
	rn := a.rename
	if rn.busy {
		return
	}
	prompts := firstPrompts(filepath.Join(projectDir(a.root(rn.p), rn.p.Dir), rn.id+".jsonl"), 5, 1000)
	if len(prompts) == 0 {
		a.notify(toastNotice, "No prompts in this session to make a title from")
		return
	}
	rn.busy = true
	// No tools and nothing saved: a title request must not act or add a session.
	cmd := a.account(rn.p).cmd(a.home, rn.p.Dir, "-p", "--no-session-persistence", "--tools", "")
	cmd.Stdin = strings.NewReader(titlePrompt + strings.Join(prompts, "\n\n"))
	id := rn.id
	go func() {
		out, err := cmd.Output()
		title, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		a.vx.PostEvent(titleEvent{id, strings.Trim(title, " \"'`*#."), err})
	}()
}

// showTitle fills the rename dialog with a generated title, unless it was
// closed or moved to another session meanwhile.
func (a *app) showTitle(ev titleEvent) {
	rn := a.rename
	if rn == nil || rn.id != ev.id {
		return
	}
	rn.busy = false
	switch {
	case ev.err != nil:
		a.notify(toastWarn, "Title generation failed: "+ev.err.Error())
	case ev.title == "":
		a.notify(toastWarn, "Claude returned no title")
	default:
		rn.title = ev.title
	}
}

// recolor changes the cursor's project color and saves it.
func (a *app) recolor(f func(*project)) {
	if len(a.projects) == 0 {
		return
	}
	f(a.projects[a.current().p])
	a.save()
}

func (a *app) toggleStar() {
	p, s, ok := a.savedSession()
	if !ok {
		return
	}
	if i := slices.Index(p.Starred, s.ID); i >= 0 {
		p.Starred = slices.Delete(p.Starred, i, i+1)
	} else {
		p.Starred = append(p.Starred, s.ID)
	}
	a.save()
	a.refresh()
}

// searchHits lists the projects and sessions whose name or title fuzzy-matches the
// query as a tree: the project with the best match first, each project's header
// (also when only its sessions match), then its matching sessions best first.
// Collapsed projects are searched too.
func (a *app) searchHits() []fuzzyMatch[row] {
	var all []row
	for pi, p := range a.projects {
		all = append(all, row{pi, rowHeader})
		for si := range p.sessions {
			all = append(all, row{pi, si})
		}
	}
	name := func(r row) string {
		if r.s == rowHeader {
			return a.projects[r.p].Name
		}
		return a.projects[r.p].sessions[r.s].Title
	}
	var groups [][]fuzzyMatch[row]
	at := map[int]int{} // project index -> its group
	for _, h := range fuzzyFilter(a.search.query, all, name) {
		g, ok := at[h.item.p]
		if !ok { // hits come best first, so groups do too
			g, at[h.item.p] = len(groups), len(groups)
			groups = append(groups, []fuzzyMatch[row]{{item: row{h.item.p, rowHeader}}})
		}
		if h.item.s == rowHeader {
			groups[g][0] = h
		} else {
			groups[g] = append(groups[g], h)
		}
	}
	return slices.Concat(groups...)
}

// searchKey edits the search; drawSearch renders it. Enter opens the highlighted
// session hit, or puts the cursor on the highlighted project.
func (a *app) searchKey(k vaxis.Key) {
	sr := a.search
	hits := a.searchHits()
	sr.sel = max(min(sr.sel, len(hits)-1), 0)
	switch {
	case k.MatchString("Escape"):
		a.search = nil
	case k.MatchString("Down") || k.MatchString("Ctrl+n"):
		sr.sel = max(min(sr.sel+1, len(hits)-1), 0)
	case k.MatchString("Up") || k.MatchString("Ctrl+p"):
		sr.sel = max(sr.sel-1, 0)
	case k.MatchString("Enter"):
		if len(hits) == 0 {
			return
		}
		r := hits[sr.sel].item
		a.search = nil
		if r.s == rowHeader {
			a.cursor = slices.Index(a.rows(), r)
			return
		}
		a.projects[r.p].Collapsed = false
		a.cursor = slices.Index(a.rows(), r)
		a.open()
	case typeKey(&sr.query, k):
		sr.sel = 0
	}
}

// settingRows are the settings dialog's rows, in order.
const (
	setTheme = iota
	setBar
	setBarH
	setSide
	setSideW
	setDensity
	setWrap
	setShell
	setDiff
	setEditorH
	setQuit
	setEditor
	setEdit
	settingRows
)

// Settings dialog tabs, picked with 1 and 2.
const (
	tabGeneral = iota
	tabFactory
)

// factoryRows are the settings dialog's Factory tab rows, in order.
const (
	facEnabled = iota
	facInterval
	facConcurrency
	facRejections
	facTimeout
	facEdit
	factoryRows
)

// settingsKey drives the settings dialog; drawSettings renders it.
func (a *app) settingsKey(k vaxis.Key) {
	st := a.set
	if st.typing {
		switch {
		case k.MatchString("Enter"):
			st.typing = false
			a.setEditorCmd(strings.TrimSpace(st.cmd))
		case k.MatchString("Escape"):
			st.typing = false
		default:
			typeKey(&st.cmd, k)
		}
		return
	}
	change := k.MatchString("Enter") || k.MatchString("space")
	switch {
	case k.MatchString("Escape"), k.MatchString(","), k.MatchString("q"):
		a.set = nil
	case k.MatchString("Up"), k.MatchString("k"), k.MatchString("Shift+Tab"): // before Tab, which Shift+Tab also matches
		st.sel = max(st.sel-1, 0)
	case k.MatchString("Down"), k.MatchString("j"), k.MatchString("Tab"):
		n := settingRows
		if st.tab == tabFactory {
			n = factoryRows
		}
		st.sel = min(st.sel+1, n-1)
	case k.MatchString("1"):
		st.tab, st.sel, st.issues = tabGeneral, 0, nil
	case k.MatchString("2"):
		st.tab, st.sel = tabFactory, 0
		a.loadFactory()
	case st.tab == tabFactory:
		a.factoryKey(k, change)
	case k.MatchString("e"), st.sel == setEdit && change:
		a.editConfig()
	case st.sel == setTheme && (k.MatchString("Left") || k.MatchString("h")):
		a.cycleTheme(-1)
	case st.sel == setTheme && (change || k.MatchString("Right") || k.MatchString("l")):
		a.cycleTheme(1)
	case st.sel == setBar && (change || k.MatchString("Left") || k.MatchString("Right")):
		a.toggleBar()
	case st.sel == setBarH && (k.MatchString("Left") || k.MatchString("h")):
		a.stepBar(-1)
	case st.sel == setBarH && (change || k.MatchString("Right") || k.MatchString("l")):
		a.stepBar(1)
	case st.sel == setSide && (change || k.MatchString("Left") || k.MatchString("Right") || k.MatchString("h") || k.MatchString("l")):
		a.toggleSide()
	case st.sel == setSideW && (k.MatchString("Left") || k.MatchString("h")):
		a.stepSide(-1)
	case st.sel == setSideW && (change || k.MatchString("Right") || k.MatchString("l")):
		a.stepSide(1)
	case st.sel == setDensity && (change || k.MatchString("Left") || k.MatchString("Right") || k.MatchString("h") || k.MatchString("l")):
		a.toggleDensity()
	case st.sel == setWrap && (change || k.MatchString("Left") || k.MatchString("Right")):
		a.toggleWrap()
	case st.sel == setShell && (k.MatchString("Left") || k.MatchString("h")):
		a.stepSplit(-1, &a.cfg.Shell.Height, "shell")
	case st.sel == setShell && (change || k.MatchString("Right") || k.MatchString("l")):
		a.stepSplit(1, &a.cfg.Shell.Height, "shell")
	case st.sel == setEditorH && (k.MatchString("Left") || k.MatchString("h")):
		a.stepSplit(-1, &a.cfg.Editor.Height, "editor")
	case st.sel == setEditorH && (change || k.MatchString("Right") || k.MatchString("l")):
		a.stepSplit(1, &a.cfg.Editor.Height, "editor")
	case st.sel == setDiff && (k.MatchString("Left") || k.MatchString("h")):
		a.stepSplit(-1, &a.cfg.Diff.Height, "diff")
	case st.sel == setDiff && (change || k.MatchString("Right") || k.MatchString("l")):
		a.stepSplit(1, &a.cfg.Diff.Height, "diff")
	case st.sel == setQuit && (change || k.MatchString("Left") || k.MatchString("Right")):
		a.toggleConfirmQuit()
	case st.sel == setEditor && change:
		st.typing, st.cmd = true, a.cfg.Editor.Cmd
	}
}

// factoryKey drives the settings dialog's Factory tab, writing each change to factory.yaml.
func (a *app) factoryKey(k vaxis.Key, change bool) {
	st, f := a.set, &a.set.fac
	dir := 0
	switch {
	case k.MatchString("Left"), k.MatchString("h"):
		dir = -1
	case change, k.MatchString("Right"), k.MatchString("l"):
		dir = 1
	}
	switch {
	case k.MatchString("e"), st.sel == facEdit && change:
		a.editFactory()
	case dir == 0, st.sel == facEdit:
	case st.sel == facEnabled:
		setFactory(a, &f.Enabled, !f.Enabled, "enabled")
	case st.sel == facInterval:
		setFactory(a, &f.Poll.Interval, step(f.Poll.Interval, dir, 30*time.Second, 30*time.Second, time.Hour), "poll", "interval")
	case st.sel == facConcurrency:
		setFactory(a, &f.Poll.Concurrency, step(f.Poll.Concurrency, dir, 1, 1, 8), "poll", "concurrency")
	case st.sel == facRejections:
		setFactory(a, &f.Limits.Rejections, step(f.Limits.Rejections, dir, 1, 1, 10), "limits", "rejections")
	case st.sel == facTimeout:
		setFactory(a, &f.Limits.SessionTimeout, step(f.Limits.SessionTimeout, dir, 5*time.Minute, 5*time.Minute, 4*time.Hour), "limits", "sessionTimeout")
	}
}

// loadFactory reads factory.yaml into the Factory tab, its issues below the rows.
func (a *app) loadFactory() {
	f, issues, err := parseFactory(factoryPath())
	if err != nil {
		issues = append(issues, err.Error())
	}
	a.set.fac, a.set.issues = f, issues
}

// setFactory writes v to factory.yaml at keys, then to *dst.
func setFactory[T any](a *app, dst *T, v T, keys ...string) {
	var val any = v
	if d, ok := val.(time.Duration); ok {
		val = shortDur(d)
	}
	if err := saveConfig(factoryPath(), val, keys...); err != nil {
		a.fail("save failed: ", err)
		return
	}
	*dst = v
}

// step moves v by dir steps of by, kept within lo..hi.
func step[T int | time.Duration](v T, dir int, by, lo, hi T) T {
	return min(max(v+T(dir)*by, lo), hi)
}

// shortDur is d without zero trailing units: 45m, 1h30m, 1m30s.
func shortDur(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
