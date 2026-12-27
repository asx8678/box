package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Choice is one option in the picker.
type Choice struct {
	Name   string
	Detail string // one-line summary
}

// Pick shows a one-screen list and returns the chosen name. It returns
// ErrCancelled if the user leaves without choosing.
func Pick(title string, choices []Choice) (string, error) {
	return PickFor(title, choices, false, false)
}

// PickFor labels the next step according to the command the user requested.
func PickFor(title string, choices []Choice, edit, dryRun bool) (string, error) {
	if len(choices) == 0 {
		return "", ErrCancelled
	}
	m := &picker{title: title, choices: choices, chosen: -1, edit: edit, dryRun: dryRun}
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return "", err
	}
	if p := final.(*picker); p.chosen >= 0 {
		return choices[p.chosen].Name, nil
	}
	return "", ErrCancelled
}

type picker struct {
	page
	title   string
	choices []Choice
	cursor  int
	chosen  int
	top     int
	edit    bool
	dryRun  bool
}

func (m *picker) Init() tea.Cmd { return tea.RequestBackgroundColor }

func (m *picker) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.page.update(msg) {
		return m, nil
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "up", "k", "shift+tab":
			m.cursor = (m.cursor - 1 + len(m.choices)) % len(m.choices)
		case "down", "j", "tab":
			m.cursor = (m.cursor + 1) % len(m.choices)
		case "home":
			m.cursor = 0
		case "end":
			m.cursor = len(m.choices) - 1
		case "pgup", "pgdown":
			_, _, rows := m.layout(layoutWidth(m.width))
			if msg.String() == "pgup" {
				m.cursor = max(0, m.cursor-rows)
			} else {
				m.cursor = min(len(m.choices)-1, m.cursor+rows)
			}
		case "enter", "space":
			m.chosen = m.cursor
			return m, tea.Quit
		case "esc", "q", "ctrl+c":
			return m, tea.Quit
		default:
			// Only accept a profile number shown on the current page.
			if n, err := strconv.Atoi(msg.String()); err == nil && n >= 1 && n <= 9 {
				_, _, rows := m.layout(layoutWidth(m.width))
				first, last := m.window(rows)
				if first <= n-1 && n-1 < last {
					m.chosen = n - 1
					return m, tea.Quit
				}
			}
		}
	case tea.MouseClickMsg:
		id := m.clicked(msg)
		switch id {
		case "cancel":
			return m, tea.Quit
		case "run":
			m.chosen = m.cursor
			return m, tea.Quit
		}
		if i, err := strconv.Atoi(strings.TrimPrefix(id, "c:")); err == nil {
			m.chosen = i
			return m, tea.Quit
		}
	case tea.MouseWheelMsg:
		if msg.Mouse().Button == tea.MouseWheelUp {
			m.cursor = max(0, m.cursor-1)
		} else {
			m.cursor = min(len(m.choices)-1, m.cursor+1)
		}
	}
	return m, nil
}

func (m *picker) layout(w int) (head, foot []line, rows int) {
	action := "Run"
	if m.edit {
		action = "Edit"
	} else if m.dryRun {
		action = "Preview"
	}
	count := fmt.Sprintf("Profile %d of %d", m.cursor+1, len(m.choices))
	head = banner(m.title, line{styled(styleDim, count)}, w)
	head = append(head, line{}, section("Choose a profile to "+strings.ToLower(action), ""), line{})
	buttons := line{
		m.button("cancel", "Cancel", secondary, false), txt("  "),
		m.button("run", action+" "+shorten(m.choices[m.cursor].Name, w-18-len(action)), primary, false), txt(" "),
	}
	foot = []line{{}, rule(w), {}, rightAlign(buttons, w), {}}
	keys := hints(w, "↑↓", "choose", "pgup pgdn", "page", "enter", strings.ToLower(action), "1–9", "if shown", "esc", "cancel")
	foot = append(foot, keys...)
	height := m.height
	if height <= 0 {
		height = 24
	}
	if height-len(head)-len(foot) < min(3, len(m.choices)) {
		head = []line{section(count, m.title)}
		foot = append([]line{rightAlign(buttons, w)}, keys...)
	}
	if height-len(head)-len(foot) < 1 {
		foot = foot[:1]
	}
	if height < 3 {
		head = nil
		foot = foot[:height-1]
	}
	return head, foot, max(1, height-len(head)-len(foot))
}

func (m *picker) window(rows int) (first, last int) {
	first = listTop(m.top, m.cursor, len(m.choices), rows)
	return first, min(len(m.choices), first+rows)
}

func (m *picker) View() tea.View {
	w := layoutWidth(m.width)
	head, foot, rows := m.layout(w)
	first, last := m.window(rows)
	m.top = first
	ls := append(head, menu(m.choices, first, last, m.cursor, m.hover, w)...)
	return m.draw(append(ls, foot...), "box")
}
