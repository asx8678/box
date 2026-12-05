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
	Host     string // as an allowed entry
	Who      string // "program/profile"
	Program  string
	Folder   string // for display; "" when the log has none
	Count    int
	Ago      string // "2 min ago"
	Reason   string
	Group    string // the label of a group that would allow it, or ""
	Wildcard string // "*.domain", or ""
	Private  bool   // it resolved into a private network: not allowed from here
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

// visible is how many rows fit between the header and the footer.
func (m *browser) visible() int {
	if m.height <= 0 {
		return 10
	}
	return min(max(m.height-20, 3), 20)
}

// move shifts the cursor and scrolls so that it stays on screen.
func (m *browser) move(delta int) {
	m.cursor = max(0, min(len(m.rows)-1, m.cursor+delta))
	switch {
	case m.cursor < m.top:
		m.top = m.cursor
	case m.cursor >= m.top+m.visible():
		m.top = m.cursor - m.visible() + 1
	}
	m.top = max(0, min(m.top, len(m.rows)-m.visible()))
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
		case "esc", "q", "ctrl+c":
			return m, tea.Quit
		}
	case tea.MouseClickMsg:
		m.note = ""
		id := m.clicked(msg)
		switch {
		case id == "close":
			return m, tea.Quit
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
	return seg{text: st.Render(" " + label + " "), id: id}
}

func (m *browser) View() tea.View {
	w := layoutWidth(m.width)
	n := len(m.rows)
	count := fmt.Sprintf("%d hosts blocked lately", n)
	if n == 1 {
		count = "1 host blocked lately"
	}
	ls := banner(m.opts.Title, line{styled(styleDim, count+" · each stays blocked until you allow it")}, w)

	where := "For every program run in the folder where it was blocked, and in the folders below it."
	if !m.folder {
		where = "For the profile that asked, in every folder where that profile is used."
	}
	ls = append(ls, line{}, section("Allow", ""),
		line{txt("    "), styled(styleDim, pad("Where", 9)),
			m.segment("scope:folder", "in its folder", m.folder), m.segment("scope:profile", "in its profile", !m.folder)})
	ls = append(ls, indent(wrap(where, styleDim, w-14), 13)...)

	ls = append(ls, line{}, section("Blocked", "newest first"))
	if n == 0 {
		ls = append(ls, line{txt("    "), styled(styleOK, "✓ nothing left to review")})
	}
	last := min(n, m.top+m.visible())
	hostWidth := 12
	for _, row := range m.rows[min(m.top, n):last] {
		hostWidth = max(hostWidth, lipgloss.Width(Printable(row.Host)))
	}
	hostWidth = min(hostWidth, max(20, w-46))
	for i := m.top; i < last; i++ {
		row := m.rows[i]
		ptr, st := "    ", stylePlain
		if i == m.cursor {
			ptr, st = "  "+styleAccent.Render("❯")+" ", styleFocus
		}
		l := line{txt(ptr), seg{text: st.Render(pad(shorten(Printable(row.Host), hostWidth), hostWidth)), id: "r:" + strconv.Itoa(i)},
			styled(styleDim, fmt.Sprintf("  %4d×  %-11s %s", row.Count, row.Ago, row.Who))}
		switch {
		case row.Private:
			l = append(l, styled(styleWarn, "  private network"))
		case row.Group != "":
			l = append(l, styled(styleDim, "  · "+row.Group))
		}
		ls = append(ls, l)
	}
	if n > m.visible() {
		ls = append(ls, line{txt("    "), styled(styleFaint, fmt.Sprintf("%d to %d of %d", m.top+1, last, n))})
	}

	ls = append(ls, line{})
	buttons := [][]seg{}
	if n > 0 {
		row := m.rows[m.cursor]
		in := ""
		if row.Folder != "" {
			in = " in " + row.Folder
		}
		ls = append(ls, indent(wrap(fmt.Sprintf("%s tried to reach %s%s and box blocked it: %s.", row.Who, row.Host, in, row.Reason),
			stylePlain, w-4), 1)...)
		buttons = append(buttons, []seg{m.button("act:"+AllowHost, "Allow", primary, false), txt("  ")})
		if row.Wildcard != "" && !row.Private {
			buttons = append(buttons, []seg{m.button("act:"+AllowWildcard, "Allow "+row.Wildcard, secondary, false), txt("  ")})
		}
		if row.Group != "" && !row.Private {
			buttons = append(buttons, []seg{m.button("act:"+AllowGroup, "Allow all of "+row.Group, secondary, false), txt("  ")})
		}
		buttons = append(buttons, []seg{m.button("act:"+Mute, "Mute", secondary, false), txt("  ")})
	}
	buttons = append(buttons, []seg{m.button("close", "Close", secondary, false), txt(" ")})
	ls = append(ls, rule(w), line{})
	ls = append(ls, indent(flow(buttons, w-2), 1)...)
	ls = append(ls, line{})
	if m.note != "" {
		st := styleOK
		if m.warn {
			st = styleWarn
		}
		ls = append(ls, indent(wrap(m.note, st, w-4), 1)...)
		ls = append(ls, line{})
	}
	ls = append(ls, hints(w, "↑↓", "choose", "tab", "folder or profile", "a", "allow", "w", "allow *.domain",
		"g", "allow its group", "m", "mute: stays blocked, no longer listed", "esc", "close")...)
	return m.draw(ls, "box")
}
