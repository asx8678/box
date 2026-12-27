package tui

import (
	"errors"
	"fmt"
	"image/color"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/asx8678/box/internal/profile"
)

func TestBlockedHostInAGroupTicksTheGroup(t *testing.T) {
	e := newTestEditor(t)
	e.p.Network = profile.NetRestricted
	e.blocked = []Blocked{
		{Host: "registry.npmjs.org", Reason: "not in the allowed network", Group: "npm", GroupLabel: "npm"},
		{Host: "registry.yarnpkg.com", Reason: "not in the allowed network", Group: "npm", GroupLabel: "npm"},
		{Host: "x.example.com", Reason: "not in the allowed network"},
	}
	e.width, e.height = 100, 60
	if !strings.Contains(plain(e.View().Content), "+ npm · registry.npmjs.org") {
		t.Fatal("the group isn't named on the button")
	}
	clickOn(t, e, e.hitsFn(), "b:0")
	p := e.build()
	if !slices.Contains(p.Allow.Groups, "npm") || len(p.Allow.Public)+len(p.Allow.Hosts) != 0 {
		t.Errorf("allow %+v", p.Allow)
	}
	// Both hosts the group covers are gone from the list; the other stays.
	if len(e.blocked) != 1 || e.blocked[0].Host != "x.example.com" {
		t.Errorf("still offered: %v", e.blocked)
	}
}

func TestUnblockedHostsCanBeRemovedOrTyped(t *testing.T) {
	e := newTestEditor(t)
	e.p.Network = profile.NetRestricted
	e.public = []string{"a.example.com", "b.example.com"}
	e.opts.FolderAdds = []string{"company", "api.stripe.com"}
	e.width, e.height = 100, 60
	view := plain(e.View().Content)
	for _, want := range []string{"Unblocked", "a.example.com", "This folder adds", "api.stripe.com"} {
		if !strings.Contains(view, want) {
			t.Errorf("the screen lacks %q", want)
		}
	}
	clickOn(t, e, e.hitsFn(), "u:0:rm")
	if !slices.Equal(e.public, []string{"b.example.com"}) {
		t.Errorf("after removing one: %v", e.public)
	}
	// Typing it under Custom is the user's own word for it: it moves.
	clickOn(t, e, e.hitsFn(), "add:host")
	typeText(e, "b.example.com")
	e.Update(press(tea.KeyEnter))
	if a := e.build().Allow; !slices.Equal(a.Hosts, []string{"b.example.com"}) || len(a.Public) != 0 {
		t.Errorf("after typing it: %+v", a)
	}
	if err := e.build().Validate("tool"); err != nil {
		t.Errorf("the profile no longer validates: %v", err)
	}
}

// applied records what the browser asked for.
type applied struct {
	i      int
	action string
	folder bool
}

func newTestBrowser(rows []BlockedRow) (*browser, *[]applied) {
	var calls []applied
	m := newBrowser(BrowseOptions{Title: "box · blocked", Rows: rows})
	m.opts.Apply = func(i int, action string, folder bool) ([]BlockedRow, string, error) {
		calls = append(calls, applied{i, action, folder})
		if action == "fail" {
			return nil, "", errors.New("can't write it")
		}
		return slices.Delete(slices.Clone(m.rows), i, i+1), "Done with " + m.rows[i].Host, nil
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return m, &calls
}

func (m *browser) hitsFn() func() *lipgloss.Compositor {
	return func() *lipgloss.Compositor { return m.hits }
}

func TestBrowseAllowsForTheFolderOrTheProfile(t *testing.T) {
	m, calls := newTestBrowser([]BlockedRow{
		{Host: "a.example.com", Who: "tool/default", Program: "tool", Folder: "~/code/shop", Count: 3, Ago: "2 min ago",
			Reason: "not in the allowed network", Wildcard: "*.example.com"},
		{Host: "registry.npmjs.org", Who: "tool/default", Program: "tool", Folder: "~/code/shop", Count: 1, Ago: "1 h ago",
			Reason: "not in the allowed network", Group: "npm"},
		{Host: "old.example.com", Who: "tool/default", Program: "tool", Count: 1, Ago: "3 days ago", Reason: "not in the allowed network"},
	})
	view := plain(m.View().Content)
	for _, want := range []string{"3 hosts blocked lately", "a.example.com", "tool/default", "~/code/shop", "Allow *.example.com"} {
		if !strings.Contains(view, want) {
			t.Errorf("the screen lacks %q:\n%s", want, view)
		}
	}
	m.Update(press('w')) // the folder is the default
	m.Update(press(tea.KeyTab))
	m.Update(press('g')) // now on registry.npmjs.org, for the profile
	want := []applied{{0, AllowWildcard, true}, {0, AllowGroup, false}}
	if !slices.Equal(*calls, want) {
		t.Fatalf("asked for %v, want %v", *calls, want)
	}
	if len(m.rows) != 1 || !strings.Contains(m.note, "Done with registry.npmjs.org") || m.warn {
		t.Errorf("rows %v, note %q", m.rows, m.note)
	}
	// A line from before box logged folders can only go to the profile.
	m.Update(press(tea.KeyTab))
	m.Update(press('a'))
	if len(*calls) != 2 || !m.warn || !strings.Contains(m.note, "press tab") {
		t.Errorf("a row without a folder: calls %v, note %q", *calls, m.note)
	}
	m.Update(press(tea.KeyTab))
	m.Update(press(tea.KeyEnter))
	if got := (*calls)[len(*calls)-1]; got != (applied{0, AllowHost, false}) || len(m.rows) != 0 {
		t.Errorf("enter: %v, rows %v", got, m.rows)
	}
	if !strings.Contains(plain(m.View().Content), "nothing left to review") {
		t.Error("an empty list should say so")
	}
	m.Update(press('a')) // nothing to act on: no call, no crash
	if len(*calls) != 3 {
		t.Errorf("acted on an empty list: %v", *calls)
	}
}

func TestBrowseDoesNotAllowWhatItShouldNot(t *testing.T) {
	m, calls := newTestBrowser([]BlockedRow{
		{Host: "lan.example.com", Who: "tool/default", Program: "tool", Folder: "~/p", Count: 1, Reason: "resolves only to private addresses",
			Private: true, Wildcard: "*.example.com", Group: "npm"},
		{Host: "example.com", Who: "tool/default", Program: "tool", Folder: "~/p", Count: 1, Reason: "not in the allowed network"},
	})
	// One key never lets a name lead into the user's own network.
	for _, key := range []rune{'a', 'w', 'g', tea.KeyEnter} {
		m.Update(press(key))
		if len(*calls) != 0 || !m.warn || !strings.Contains(m.note, "box -e tool") {
			t.Fatalf("key %q on a private host: calls %v, note %q", key, *calls, m.note)
		}
	}
	if view := plain(m.View().Content); strings.Contains(view, "Allow *.example.com") || !strings.Contains(view, "private network") {
		t.Errorf("a private host is offered more widely:\n%s", view)
	}
	m.Update(press(tea.KeyDown))
	m.Update(press('w'))
	m.Update(press('g'))
	if len(*calls) != 0 || !m.warn {
		t.Errorf("nothing wider to offer, yet: %v, note %q", *calls, m.note)
	}
	// Muting only hides it, so that is fine for any row.
	m.Update(press(tea.KeyUp))
	m.Update(press('m'))
	if !slices.Equal(*calls, []applied{{0, Mute, true}}) {
		t.Errorf("mute: %v", *calls)
	}
	// What Apply refuses is shown, and nothing changes.
	m.opts.Apply = func(int, string, bool) ([]BlockedRow, string, error) { return nil, "", errors.New("can't write it") }
	m.Update(press('a'))
	if len(m.rows) != 1 || !m.warn || !strings.Contains(m.note, "can't write it") {
		t.Errorf("a failed change: rows %v, note %q", m.rows, m.note)
	}
}

func TestBrowseScrollsAndClicks(t *testing.T) {
	var rows []BlockedRow
	for i := range 60 {
		rows = append(rows, BlockedRow{Host: fmt.Sprintf("host-%02d.example.com", i), Who: "tool/default", Program: "tool", Folder: "~/p", Count: 1})
	}
	rows[1].Host = "evil\x1b]0;title\x07.example.com"
	m, calls := newTestBrowser(rows)
	if strings.Contains(m.View().Content, "\x1b]0;title") {
		t.Error("a raw escape sequence from a host name reached the screen")
	}
	for range 45 {
		m.Update(press(tea.KeyDown))
	}
	if m.cursor != 45 || m.cursor < m.top || m.cursor >= m.top+m.visible() {
		t.Errorf("cursor %d is off the screen (top %d, %d rows)", m.cursor, m.top, m.visible())
	}
	if view := plain(m.View().Content); !strings.Contains(view, "host-45.example.com") || strings.Contains(view, "host-00.example.com") {
		t.Errorf("the list didn't scroll:\n%s", view)
	}
	for range 100 {
		m.Update(press(tea.KeyDown))
	}
	if m.cursor != 59 {
		t.Errorf("cursor %d ran past the end", m.cursor)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	clickOn(t, m, m.hitsFn(), "r:2")
	clickOn(t, m, m.hitsFn(), "scope:profile")
	clickOn(t, m, m.hitsFn(), "act:"+Mute)
	if !slices.Equal(*calls, []applied{{2, Mute, false}}) || len(m.rows) != 59 {
		t.Errorf("clicks: %v, %d rows", *calls, len(m.rows))
	}
	if _, cmd := m.Update(press(tea.KeyEscape)); cmd == nil {
		t.Error("esc should close the browser")
	}
}

func TestBrowseKeepsDestinationAndSelectionVisible(t *testing.T) {
	var rows []BlockedRow
	for i := range 40 {
		rows = append(rows, BlockedRow{Host: "same.example.com", Who: "tool/default", Program: "tool",
			Folder: fmt.Sprintf("~/project-%02d", i), Count: 1, Reason: "not in the allowed network"})
	}
	m, calls := newTestBrowser(rows)
	m.move(18)
	m.View()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	check := func(folder string) {
		t.Helper()
		view := plain(m.View().Content)
		if !strings.Contains(view, folder) || !strings.Contains(view, "❯ same.example.com") ||
			m.cursor < m.top || m.cursor >= m.top+m.visible() || strings.Count(view, "\n")+1 > m.height {
			t.Fatalf("expected %s and selected host on screen:\n%s", folder, view)
		}
	}
	check("~/project-18")
	m.Update(press(tea.KeyDown))
	m.note = strings.Repeat("message ", 14)
	check("~/project-19")
	m.Update(press('a'))
	if !slices.Equal(*calls, []applied{{19, AllowHost, true}}) {
		t.Errorf("wrong destination: %v", *calls)
	}
}

// The screen is never taller or wider than the terminal, so nothing it
// says scrolls away and no line wraps under another.
func TestBrowseFitsTheTerminal(t *testing.T) {
	var rows []BlockedRow
	for i := range 30 {
		rows = append(rows, BlockedRow{Host: fmt.Sprintf("host-%02d.a-rather-long-name.example.com", i), Who: "kiro-cli/default", Program: "kiro-cli",
			Folder: "~/code/shop", Count: 1, Ago: "2 min ago", Reason: "not in the allowed network", Wildcard: "*.example.com",
			Group: "AWS", GroupNote: "Reaches every AWS account and S3 bucket, not only yours."})
	}
	for _, size := range [][2]int{{100, 40}, {80, 24}, {80, 15}, {60, 20}, {40, 30}} {
		m, _ := newTestBrowser(rows)
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.Update(press(tea.KeyDown))
		m.note = "Allowed the npm group in ~/code/shop, for every restricted program run there. u undoes this."
		lines := strings.Split(plain(m.View().Content), "\n")
		widest := 0
		for _, l := range lines {
			widest = max(widest, lipgloss.Width(l))
		}
		if len(lines) > size[1] || widest > size[0] {
			t.Errorf("%dx%d: the screen is %d lines, %d wide", size[0], size[1], len(lines), widest)
		}
		if view := strings.Join(lines, "\n"); !strings.Contains(view, "host-01") {
			t.Errorf("%dx%d: the chosen row isn't on screen:\n%s", size[0], size[1], view)
		}
	}
}

func TestBrowseShowsAGroupsCautionAndCanUndo(t *testing.T) {
	m, calls := newTestBrowser([]BlockedRow{
		{Host: "s3.amazonaws.com", Who: "tool/default", Program: "tool", Folder: "~/p", Count: 1, Reason: "not in the allowed network",
			Group: "AWS", GroupNote: "Reaches every AWS account and S3 bucket, not only yours."},
	})
	muted := 2
	m.opts.Muted = func() int { return muted }
	undone := 0
	m.opts.Undo = func() ([]BlockedRow, string, error) {
		undone++
		return m.opts.Rows, "Took the AWS group back from ~/p.", nil
	}
	view := plain(m.View().Content)
	for _, want := range []string{"Reaches every AWS account", "2 muted", "u undo"} {
		if !strings.Contains(view, want) {
			t.Errorf("the screen lacks %q:\n%s", want, view)
		}
	}
	m.Update(press('g'))
	if len(*calls) != 1 || len(m.rows) != 0 {
		t.Fatalf("g: %v, rows %v", *calls, m.rows)
	}
	m.Update(press('u'))
	if undone != 1 || len(m.rows) != 1 || !strings.Contains(m.note, "Took the AWS group back") || m.warn {
		t.Errorf("u: undone %d, rows %v, note %q", undone, m.rows, m.note)
	}
	m.opts.Undo = func() ([]BlockedRow, string, error) { return nil, "", errors.New("can't write it") }
	m.Update(press('u'))
	if len(m.rows) != 1 || !m.warn || !strings.Contains(m.note, "can't write it") {
		t.Errorf("a failed undo: rows %v, note %q", m.rows, m.note)
	}
}

// A name can't hide what it is: characters that change the direction of
// text or take no room are shown, like control characters.
func TestPrintableShowsHiddenCharacters(t *testing.T) {
	for in, want := range map[string]string{
		"evil\u202etxt.exe": "evil\\u202etxt.exe", // right-to-left override
		"a\u200bb":          "a\\u200bb",          // zero-width space
		"x\u2066y\u2069":    "x\\u2066y\\u2069",   // isolates
		"line\u2028break":   "line\\u2028break",   // line separator
		"\ufeffbom":         "\\ufeffbom",
		"tab\there":         "tab\\x09here",
		"café 日本 ünï ⚡":     "café 日本 ünï ⚡",
	} {
		if got := Printable(in); got != want {
			t.Errorf("Printable(%q) = %q, want %q", in, got, want)
		}
	}
}

// On a light terminal the text boxes take the light colours too.
func TestTextBoxesFollowALightTerminal(t *testing.T) {
	t.Cleanup(func() { applyTheme(true) })
	e := newTestEditor(t)
	e.Update(tea.BackgroundColorMsg{Color: color.White})
	light := textinput.DefaultStyles(false)
	for name, s := range map[string]textinput.Styles{"name": e.name.Styles(), "input": e.input.Styles()} {
		if fmt.Sprint(s.Blurred.Text.GetForeground()) != fmt.Sprint(light.Blurred.Text.GetForeground()) {
			t.Errorf("%s box: blurred text %v, want the light %v", name, s.Blurred.Text.GetForeground(), light.Blurred.Text.GetForeground())
		}
	}
}

func TestBoxThemeFixesThePalette(t *testing.T) {
	t.Cleanup(func() { SetTheme(""); applyTheme(true); themeKnown = false })
	if err := SetTheme("light"); err != nil || themeDark || !themeKnown {
		t.Fatalf("light: err %v, dark %v, known %v", err, themeDark, themeKnown)
	}
	e := newTestEditor(t)
	e.Update(tea.BackgroundColorMsg{Color: color.Black}) // the terminal's answer doesn't override it
	if themeDark {
		t.Error("BOX_THEME=light was overridden by the terminal")
	}
	if got, want := fmt.Sprint(e.input.Styles().Blurred.Text.GetForeground()), fmt.Sprint(textinput.DefaultStyles(false).Blurred.Text.GetForeground()); got != want {
		t.Errorf("text box: %s, want %s", got, want)
	}
	if err := SetTheme("Dark"); err != nil || !themeDark {
		t.Errorf("Dark: %v", err)
	}
	if err := SetTheme("blue"); err == nil || !strings.Contains(err.Error(), "BOX_THEME") || !themeDark {
		t.Errorf("blue: err %v, dark %v", err, themeDark)
	}
	if err := SetTheme("auto"); err != nil {
		t.Fatal(err)
	}
	e.Update(tea.BackgroundColorMsg{Color: color.White})
	if themeDark {
		t.Error("auto doesn't follow the terminal")
	}
	themeKnown = false
	if !launchDim().GetFaint() {
		t.Error("with no theme known, the launch line should let the terminal dim its own colour")
	}
	themeKnown = true
	if launchDim().GetFaint() {
		t.Error("with a known theme, the launch line uses the palette")
	}
}

func TestChoicesAreMarkedWithoutColour(t *testing.T) {
	t.Cleanup(func() { markChoices = false })
	markChoices = true
	e := newTestEditor(t)
	view := plain(e.View().Content)
	if !strings.Contains(view, "[read-write]") || strings.Contains(view, "[read-only]") || !strings.Contains(view, "[off]") {
		t.Errorf("the chosen halves aren't marked:\n%s", view)
	}
	m, _ := newTestBrowser([]BlockedRow{{Host: "a.example.com", Who: "t/d", Program: "t", Folder: "~/p", Count: 1}})
	if v := plain(m.View().Content); !strings.Contains(v, "[in its folder]") || strings.Contains(v, "[in its profile]") {
		t.Errorf("the browser's toggle isn't marked:\n%s", v)
	}
	markChoices = false
	if strings.Contains(plain(e.View().Content), "[read-write]") {
		t.Error("with colour, the toggle shouldn't change")
	}
}

// Every screen fits a narrow terminal: nothing is wider than it.
func TestScreensFitANarrowTerminal(t *testing.T) {
	for _, cols := range []int{40, 30, 24} {
		e := newTestEditor(t)
		e.p.Network = profile.NetRestricted
		e.Update(tea.WindowSizeMsg{Width: cols, Height: 40})
		p := &picker{title: "box · tool · which profile?", choices: []Choice{{"default", "net off · project read-write"}, {"web", "net on"}}, chosen: -1}
		p.Update(tea.WindowSizeMsg{Width: cols, Height: 20})
		c := &confirm{title: "box · reset tool", body: []string{"Profiles to delete: default, web"}, question: "Reset tool?"}
		c.Update(tea.WindowSizeMsg{Width: cols, Height: 20})
		for name, content := range map[string]string{"editor": e.View().Content, "picker": p.View().Content, "confirm": c.View().Content} {
			for i, l := range strings.Split(plain(content), "\n") {
				if w := lipgloss.Width(l); w > cols {
					t.Errorf("%s at %d columns: line %d is %d wide: %q", name, cols, i, w, l)
					break
				}
			}
		}
	}
}

func TestTheEditorWarnsWhatAWholeGroupReaches(t *testing.T) {
	e := newTestEditor(t)
	e.p.Network = profile.NetRestricted
	e.blocked = []Blocked{{Host: "s3.amazonaws.com", Reason: "not in the allowed network", Group: "aws", GroupLabel: "AWS"}}
	if help := e.describe("b:0"); !strings.Contains(help, "whole group") || !strings.Contains(help, "every AWS account") {
		t.Errorf("help %q", help)
	}
}
