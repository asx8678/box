package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// BlockedRow is one host a restricted network refused, in the browser: for
// one profile, in one folder.
type BlockedRow struct {
	Host    string // as an allowed entry
	Who     string // "program/profile"
	Program string
	Folder  string // for display; "" when the log has none
	Count   int
	Ago     string // "2 min ago"
	Reason  string
	Group   string // the label of a group that would allow it, or ""
	// GroupNote is the group's caution, such as whose accounts it reaches.
	GroupNote string
	Wildcard  string // "*.domain", or ""
	Private   bool   // it resolved into a private network: not allowed from here
}

// What the browser asks Apply to do with a row.
const (
	AllowHost     = "host"
	AllowWildcard = "wildcard"
	AllowGroup    = "group"
	Mute          = "mute"
)

// BrowseOptions are the browser's rows and how it changes anything.
type BrowseOptions struct {
	Title string
	Rows  []BlockedRow
	// Apply carries out an action on row i, for the row's folder or else for
	// its profile, and returns the rows still blocked and a line saying what
	// it did. The browser itself changes nothing.
	Apply func(i int, action string, folder bool) ([]BlockedRow, string, error)
	// Undo takes back the last thing Apply changed, the same way.
	Undo func() ([]BlockedRow, string, error)
	// Muted is how many hosts are muted: blocked, but not among Rows.
	Muted func() int
}

// Browse shows the blocked hosts, newest first, until the user leaves. Each
// one can be allowed, as it is or more widely, or muted.
func Browse(opts BrowseOptions) error {
	_, err := tea.NewProgram(newBrowser(opts)).Run()
	return err
}

type browser struct {
	page
	opts   BrowseOptions
	rows   []BlockedRow
	cursor int
	top    int  // the first row on screen
	folder bool // allow for the row's folder, not for its profile
	note   string
	warn   bool
}

func newBrowser(opts BrowseOptions) *browser {
	return &browser{opts: opts, rows: opts.Rows, folder: true}
}

func (m *browser) Init() tea.Cmd { return tea.RequestBackgroundColor }

// visible is how many rows of the list fit on the screen.
func (m *browser) visible() int { return m.layout(m.cols()).rows }

// move shifts the cursor and scrolls so that it stays on screen.
func (m *browser) move(delta int) {
	m.cursor = max(0, min(len(m.rows)-1, m.cursor+delta))
	m.top = listTop(m.top, m.cursor, len(m.rows), m.visible())
}

func (m *browser) say(warn bool, format string, a ...any) {
	m.note, m.warn = fmt.Sprintf(format, a...), warn
}

// act asks Apply for action on the row under the cursor, after the checks
// that need no file: something to offer, and nothing a single key shouldn't do.
func (m *browser) act(action string) {
	if len(m.rows) == 0 || m.opts.Apply == nil {
		return
	}
	row := m.rows[m.cursor]
	switch {
	case action == Mute:
	case row.Private:
		m.say(true, "%s resolves into a private network, so one key doesn't allow it. If you mean to, type it under Custom: box -e %s",
			row.Host, row.Program)
		return
	case action == AllowWildcard && row.Wildcard == "":
		m.say(true, "There is no wider name to offer for %s.", row.Host)
		return
	case action == AllowGroup && row.Group == "":
		m.say(true, "None of the groups allows %s.", row.Host)
		return
	case m.folder && row.Folder == "":
		m.say(true, "box hadn't recorded the folder when this was blocked: press tab to allow it in the profile instead.")
		return
	}
	rows, note, err := m.opts.Apply(m.cursor, action, m.folder)
	if err != nil {
		m.say(true, "%v", err)
		return
	}
	m.rows = rows
	m.say(false, "%s", note)
	m.move(0)
}

// undo takes back the last change this visit made.
func (m *browser) undo() {
	if m.opts.Undo == nil {
		return
	}
	rows, note, err := m.opts.Undo()
	if err != nil {
		m.say(true, "%v", err)
		return
	}
	m.rows = rows
	m.say(false, "%s", note)
	m.move(0)
}

func (m *browser) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.page.update(msg) {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		m.note = ""
		switch msg.String() {
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "pgup":
			m.move(-m.visible())
		case "pgdown":
			m.move(m.visible())
		case "home":
			m.move(-len(m.rows))
		case "end":
			m.move(len(m.rows))
		case "tab", "shift+tab", "left", "right":
			m.folder = !m.folder
		case "enter", "a":
			m.act(AllowHost)
		case "w":
			m.act(AllowWildcard)
		case "g":
			m.act(AllowGroup)
		case "m":
			m.act(Mute)
		case "u", "ctrl+z":
			m.undo()
		case "esc", "q", "ctrl+c":
			return m, tea.Quit
		}
	case tea.MouseClickMsg:
		m.note = ""
		id := m.clicked(msg)
		switch {
		case id == "close":
			return m, tea.Quit
		case id == "undo":
			m.undo()
		case id == "scope:folder":
			m.folder = true
		case id == "scope:profile":
			m.folder = false
		case strings.HasPrefix(id, "act:"):
			m.act(strings.TrimPrefix(id, "act:"))
		case strings.HasPrefix(id, "r:"):
			if i, err := strconv.Atoi(strings.TrimPrefix(id, "r:")); err == nil && i < len(m.rows) {
				m.cursor = i
			}
		}
	case tea.MouseWheelMsg:
		if msg.Mouse().Button == tea.MouseWheelUp {
			m.move(-1)
		} else {
			m.move(1)
		}
	}
	return m, nil
}

// segment is one half of the folder-or-profile toggle.
func (m *browser) segment(id, label string, on bool) seg {
	st := segOff
	switch {
	case on:
		st = segOn
	case m.hover == id:
		st = segOffHover
	}
	return seg{text: choice(st, label, on), id: id}
}

// cols and lines are the terminal's size, or a usual one before it is known.
func (m *browser) cols() int {
	if m.width <= 0 {
		return 80
	}
	return min(m.width, 100)
}

func (m *browser) lines() int {
	if m.height <= 0 {
		return 40
	}
	return m.height
}

// browseLayout is the screen in parts: the list gets the lines the others
// leave.
type browseLayout struct {
	head, scope, foot []line
	rows              int // how many rows of the list fit
}

// layout fits the screen to the terminal. It starts with everything and,
// while the list would get fewer than three rows, gives up first the big
// header, then the explanation of where hosts are allowed, then the
// spacing and the full sentence about the chosen row. A group's caution,
// the buttons, the note and the keys always stay.
func (m *browser) layout(w int) browseLayout {
	l := browseLayout{head: m.header(w, false), scope: m.scope(w, false), foot: m.footer(w, false)}
	n := len(m.rows)
	avail := func() int { return m.lines() - len(l.head) - len(l.scope) - len(l.foot) - 1 } // 1: the list's title
	for _, shrink := range []func(){
		func() { l.head = m.header(w, true) },
		func() { l.scope = m.scope(w, true) },
		func() { l.foot = m.footer(w, true) },
	} {
		if avail() >= max(1, min(n, 3)) {
			break
		}
		shrink()
	}
	l.rows = avail()
	if n > l.rows {
		l.rows-- // the "1 to 9 of 30" line
	}
	l.rows = max(1, l.rows)
	return l
}

func (m *browser) header(w int, compact bool) []line {
	count := fmt.Sprintf("%d hosts blocked lately", len(m.rows))
	if len(m.rows) == 1 {
		count = "1 host blocked lately"
	}
	if m.opts.Muted != nil {
		if k := m.opts.Muted(); k > 0 {
			count += fmt.Sprintf(" · %d muted (box --unmute HOST)", k)
		}
	}
	if compact {
		return []line{{txt(" "), styled(styleBrand, "✻ box"), styled(styleFaint, "  │  "), txt(Printable(m.opts.Title) + "  "), styled(styleDim, count)}}
	}
	return append(banner(m.opts.Title, line{styled(styleDim, count)}, w), line{})
}

func (m *browser) scope(w int, compact bool) []line {
	folder, profile := "in its folder", "in its profile"
	if w < 56 {
		folder, profile = "folder", "profile"
	}
	label := "Where"
	if compact {
		label = "Allow"
	}
	toggle := line{txt("    "), styled(styleDim, pad(label, 9)),
		m.segment("scope:folder", folder, m.folder), m.segment("scope:profile", profile, !m.folder)}
	if compact {
		return []line{toggle}
	}
	where := "For every program run in the folder where it was blocked, and in the folders below it."
	if !m.folder {
		where = "For the profile that asked, in every folder where that profile is used."
	}
	ls := []line{section("Allow", ""), toggle}
	ls = append(ls, indent(wrap(where, styleDim, w-6), 4)...)
	return append(ls, line{})
}

func (m *browser) footer(w int, compact bool) []line {
	n := len(m.rows)
	var detail, caution []line
	var buttons [][]seg
	if n > 0 {
		row := m.rows[max(0, min(m.cursor, n-1))]
		in := ""
		if row.Folder != "" {
			in = " in " + row.Folder
		}
		detail = indent(wrap(fmt.Sprintf("%s tried to reach %s%s and box blocked it: %s.", row.Who, Printable(row.Host), in, row.Reason),
			stylePlain, w-4), 1)
		buttons = append(buttons, []seg{m.button("act:"+AllowHost, "Allow", primary, false), txt("  ")})
		if row.Wildcard != "" && !row.Private {
			buttons = append(buttons, []seg{m.button("act:"+AllowWildcard, "Allow "+row.Wildcard, secondary, false), txt("  ")})
		}
		if row.Group != "" && !row.Private {
			buttons = append(buttons, []seg{m.button("act:"+AllowGroup, "Allow all of "+row.Group, secondary, false), txt("  ")})
			if row.GroupNote != "" {
				// What the whole group reaches, before anyone presses g.
				caution = indent(wrap("⚠ All of "+row.Group+": "+row.GroupNote, styleWarn, w-4), 1)
			}
		}
		buttons = append(buttons, []seg{m.button("act:"+Mute, "Mute", secondary, false), txt("  ")})
	}
	if m.opts.Undo != nil {
		buttons = append(buttons, []seg{m.button("undo", "Undo", secondary, false), txt("  ")})
	}
	buttons = append(buttons, []seg{m.button("close", "Close", secondary, false), txt(" ")})
	btn := indent(flow(buttons, w-2), 1)
	var note []line
	if m.note != "" {
		st := styleOK
		if m.warn {
			st = styleWarn
		}
		note = indent(wrap(m.note, st, w-4), 1)
	}
	keys := []string{"↑↓", "choose", "tab", "folder or profile", "a", "allow", "w", "*.domain", "g", "group", "m", "mute"}
	if m.opts.Undo != nil {
		keys = append(keys, "u", "undo")
	}
	keys = append(keys, "esc", "close")
	keyLines := hints(w, keys...)

	var ls []line
	if compact {
		ls = append(ls, caution...)
		ls = append(ls, btn...)
		ls = append(ls, note...)
		return append(ls, keyLines...)
	}
	ls = append(ls, line{})
	ls = append(ls, detail...)
	ls = append(ls, caution...)
	ls = append(ls, rule(w), line{})
	ls = append(ls, btn...)
	ls = append(ls, line{})
	if len(note) > 0 {
		ls = append(ls, note...)
		ls = append(ls, line{})
	}
	return append(ls, keyLines...)
}

// shortenMiddle keeps both ends of s within n columns: a host name differs
// from its neighbours at the start and says whose it is at the end.
func shortenMiddle(s string, n int) string {
	r := []rune(s)
	if n < 5 || len(r) <= n {
		return s
	}
	head := (n - 1) / 2
	return string(r[:head]) + "…" + string(r[len(r)-(n-1-head):])
}

func (m *browser) View() tea.View {
	w := m.cols()
	lay := m.layout(w)
	n := len(m.rows)
	ls := append([]line{}, lay.head...)
	ls = append(ls, lay.scope...)
	// The compact footer omits the detailed sentence. Always name the
	// selected destination above the rows, including in a short terminal.
	destination := "newest first"
	if n > 0 {
		row := m.rows[m.cursor]
		destination = "profile " + row.Who
		if m.folder {
			destination = "folder unknown"
			if row.Folder != "" {
				destination = "folder " + shortenMiddle(Printable(row.Folder), max(5, w-20))
			}
		}
	}
	ls = append(ls, section("Blocked", destination))
	if n == 0 {
		ls = append(ls, line{txt("    "), styled(styleOK, "✓ nothing left to review")})
	}
	// Resizing, changing scope and showing a note can all resize the list.
	m.top = listTop(m.top, m.cursor, n, lay.rows)
	top := m.top
	last := min(n, top+lay.rows)
	hostWidth := 12
	for _, row := range m.rows[top:last] {
		hostWidth = max(hostWidth, lipgloss.Width(Printable(row.Host)))
	}
	hostWidth = min(hostWidth, max(16, w-40))
	for i := top; i < last; i++ {
		row := m.rows[i]
		ptr, st := "    ", stylePlain
		if i == m.cursor {
			ptr, st = "  "+styleAccent.Render("❯")+" ", styleFocus
		}
		l := line{txt(ptr), seg{text: st.Render(pad(shortenMiddle(Printable(row.Host), hostWidth), hostWidth)), id: "r:" + strconv.Itoa(i)},
			styled(styleDim, fmt.Sprintf("  %4d×  %-11s %s", row.Count, row.Ago, row.Who))}
		switch {
		case row.Private:
			l = append(l, styled(styleWarn, "  private network"))
		case row.Group != "":
			l = append(l, styled(styleDim, "  · "+row.Group))
		}
		ls = append(ls, l)
	}
	if n > lay.rows {
		ls = append(ls, line{txt("    "), styled(styleFaint, fmt.Sprintf("%d to %d of %d", top+1, last, n))})
	}
	ls = append(ls, lay.foot...)
	for i := range ls {
		ls[i] = fit(ls[i], w)
	}
	return m.draw(ls, "box")
}
