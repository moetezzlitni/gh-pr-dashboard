package app

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/moetezzlitni/gh-pr-dashboard/internal/github"
)

type queue int

const (
	requestedQueue queue = iota
	myQueue
)

type inputMode int

const (
	noInput inputMode = iota
	requestChangesInput
	commentInput
)

type queueLoadedMsg struct {
	queue queue
	prs   []github.PullRequest
	err   error
}

type diffLoadedMsg struct {
	text string
	err  error
}

type reviewSentMsg struct{ err error }

type prItem struct{ pr github.PullRequest }

func (i prItem) Title() string { return fmt.Sprintf("%s  %s", i.pr.Repository, i.pr.Title) }
func (i prItem) Description() string {
	return fmt.Sprintf("#%d · @%s · %s · updated %s", i.pr.Number, i.pr.User.Login, i.pr.CheckState, age(i.pr.UpdatedAt))
}
func (i prItem) FilterValue() string {
	return i.pr.Repository + " " + i.pr.Title + " " + i.pr.User.Login
}

type model struct {
	client       *github.Client
	ctx          context.Context
	active       queue
	requested    []github.PullRequest
	mine         []github.PullRequest
	list         list.Model
	viewport     viewport.Model
	width        int
	height       int
	loading      bool
	detail       bool
	diffMode     bool
	diffLoading  bool
	inputMode    inputMode
	input        textinput.Model
	confirm      string
	confirmEvent string
	pendingBody  string
	status       string
	err          string
}

var (
	accent = lipgloss.NewStyle().Foreground(lipgloss.Color("81")).Bold(true)
	muted  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	bad    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	good   = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
)

// Run starts the terminal dashboard.
func Run(client *github.Client) error {
	items := []list.Item{}
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = true
	l := list.New(items, delegate, 0, 0)
	l.SetShowTitle(false)
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(true)
	l.DisableQuitKeybindings()

	input := textinput.New()
	input.Prompt = "Review comment: "
	input.CharLimit = 20000
	input.Width = 72

	m := model{
		client:   client,
		ctx:      context.Background(),
		active:   requestedQueue,
		list:     l,
		input:    input,
		loading:  true,
		status:   "Loading your pull requests…",
		viewport: viewport.New(0, 0),
	}
	program := tea.NewProgram(m, tea.WithAltScreen())
	_, err := program.Run()
	return err
}

func (m model) Init() tea.Cmd {
	return tea.Batch(m.load(requestedQueue), m.load(myQueue))
}

func (m model) load(which queue) tea.Cmd {
	return func() tea.Msg {
		query := "is:pr is:open review-requested:@me"
		if which == myQueue {
			query = "is:pr is:open author:@me"
		}
		prs, err := m.client.Search(m.ctx, query)
		if err == nil {
			prs = m.client.Enrich(m.ctx, prs)
		}
		return queueLoadedMsg{queue: which, prs: prs, err: err}
	}
}

func (m model) fetchDiff(pr github.PullRequest) tea.Cmd {
	return func() tea.Msg {
		text, err := m.client.Diff(m.ctx, pr)
		return diffLoadedMsg{text: text, err: err}
	}
}

func (m model) submitReview(pr github.PullRequest, event, body string) tea.Cmd {
	return func() tea.Msg {
		return reviewSentMsg{err: m.client.SubmitReview(m.ctx, pr, event, body)}
	}
}

func (m model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.list.SetSize(msg.Width, max(5, msg.Height-8))
		m.viewport.Width = max(20, msg.Width-4)
		m.viewport.Height = max(5, msg.Height-12)
		return m, nil
	case queueLoadedMsg:
		if msg.queue == requestedQueue {
			m.requested = msg.prs
		} else {
			m.mine = msg.prs
		}
		if msg.err != nil {
			m.err = msg.err.Error()
			m.status = "Could not load pull requests"
		} else {
			m.err = ""
			m.status = "Updated " + time.Now().Format("15:04:05")
		}
		m.loading = false
		m.syncList()
		return m, nil
	case diffLoadedMsg:
		m.diffLoading = false
		if msg.err != nil {
			m.err = msg.err.Error()
		} else if strings.TrimSpace(msg.text) == "" {
			m.viewport.SetContent("GitHub returned an empty diff.")
			m.diffMode = true
			m.err = ""
		} else {
			m.viewport.SetContent(colorizeDiff(msg.text))
			m.diffMode = true
			m.err = ""
		}
		return m, nil
	case reviewSentMsg:
		m.confirm = ""
		if msg.err != nil {
			m.err = msg.err.Error()
			m.status = "Review was not submitted"
		} else {
			m.err = ""
			m.status = "Review submitted successfully"
			m.loading = true
			return m, tea.Batch(m.load(requestedQueue), m.load(myQueue))
		}
		return m, nil
	case tea.KeyMsg:
		if m.confirm != "" {
			switch msg.String() {
			case "y", "Y":
				pr, ok := m.selectedPR()
				if !ok {
					m.confirm = ""
					return m, nil
				}
				event := m.confirmEvent
				body := m.pendingBody
				m.pendingBody = ""
				m.confirm = ""
				m.status = "Submitting review…"
				return m, m.submitReview(pr, event, body)
			case "n", "N", "esc":
				m.confirm = ""
				m.pendingBody = ""
				m.status = "Cancelled"
			}
			return m, nil
		}
		if m.inputMode != noInput {
			switch msg.String() {
			case "esc":
				m.inputMode = noInput
				m.input.Blur()
				return m, nil
			case "enter":
				body := strings.TrimSpace(m.input.Value())
				if body == "" {
					m.err = "Write a short review comment before submitting."
					return m, nil
				}
				_, ok := m.selectedPR()
				if !ok {
					m.inputMode = noInput
					return m, nil
				}
				event := "COMMENT"
				if m.inputMode == requestChangesInput {
					event = "REQUEST_CHANGES"
				}
				m.inputMode = noInput
				m.input.Blur()
				m.pendingBody = body
				m.confirmEvent = event
				label := "comment"
				if event == "REQUEST_CHANGES" {
					label = "request changes"
				}
				m.confirm = "Submit this " + label + " review? [y/N]"
				return m, nil
			}
			var command tea.Cmd
			m.input, command = m.input.Update(msg)
			return m, command
		}
		if m.detail {
			if m.diffMode {
				if msg.String() == "q" || msg.String() == "ctrl+c" {
					return m, tea.Quit
				}
				if msg.String() == "esc" || msg.String() == "backspace" {
					m.diffMode = false
					return m, nil
				}
				var command tea.Cmd
				m.viewport, command = m.viewport.Update(msg)
				return m, command
			}
			switch msg.String() {
			case "esc", "backspace":
				m.detail = false
				m.err = ""
				return m, nil
			case "d":
				if pr, ok := m.selectedPR(); ok {
					m.diffLoading = true
					m.err = ""
					return m, m.fetchDiff(pr)
				}
			case "a":
				m.confirm = "Approve this pull request? [y/N]"
				m.confirmEvent = "APPROVE"
				return m, nil
			case "x":
				m.inputMode = requestChangesInput
				m.input.Prompt = "Why changes are needed: "
				m.input.SetValue("")
				m.input.Focus()
				return m, textinput.Blink
			case "c":
				m.inputMode = commentInput
				m.input.Prompt = "Review comment: "
				m.input.SetValue("")
				m.input.Focus()
				return m, textinput.Blink
			case "o":
				if pr, ok := m.selectedPR(); ok {
					if err := exec.Command("gh", "browse", pr.HTMLURL).Start(); err != nil {
						m.err = "Could not open the browser: " + err.Error()
					}
				}
			case "q", "ctrl+c":
				return m, tea.Quit
			}
			return m, nil
		}

		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "tab":
			if m.active == requestedQueue {
				m.active = myQueue
			} else {
				m.active = requestedQueue
			}
			m.err = ""
			m.syncList()
			return m, nil
		case "ctrl+r":
			m.loading = true
			m.status = "Refreshing pull requests…"
			m.err = ""
			return m, tea.Batch(m.load(requestedQueue), m.load(myQueue))
		case "enter":
			if _, ok := m.selectedPR(); ok {
				m.detail = true
				m.err = ""
			}
			return m, nil
		case "o":
			if pr, ok := m.selectedPR(); ok {
				if err := exec.Command("gh", "browse", pr.HTMLURL).Start(); err != nil {
					m.err = "Could not open the browser: " + err.Error()
				}
			}
			return m, nil
		}
	}

	var command tea.Cmd
	m.list, command = m.list.Update(message)
	return m, command
}

func (m *model) syncList() {
	prs := m.requested
	title := "Review requested"
	if m.active == myQueue {
		prs = m.mine
		title = "My open pull requests"
	}
	items := make([]list.Item, len(prs))
	for i, pr := range prs {
		items[i] = prItem{pr: pr}
	}
	delegate := list.NewDefaultDelegate()
	delegate.ShowDescription = true
	m.list = list.New(items, delegate, m.width, max(5, m.height-8))
	m.list.Title = title
	m.list.SetShowStatusBar(false)
	m.list.SetShowHelp(false)
	m.list.SetFilteringEnabled(true)
	m.list.DisableQuitKeybindings()
}

func (m model) selectedPR() (github.PullRequest, bool) {
	item, ok := m.list.SelectedItem().(prItem)
	return item.pr, ok
}

func (m model) View() string {
	var out strings.Builder
	out.WriteString(accent.Render("gh-pr-dashboard"))
	out.WriteString("  ")
	if m.active == requestedQueue {
		out.WriteString(accent.Render("Review requested"))
		out.WriteString(muted.Render("  ·  My PRs: tab"))
	} else {
		out.WriteString(muted.Render("Review requested: tab  ·  "))
		out.WriteString(accent.Render("My open PRs"))
	}
	if m.loading {
		out.WriteString(muted.Render("  ·  Loading…"))
	}
	out.WriteString("\n")

	if m.detail {
		pr, ok := m.selectedPR()
		if !ok {
			out.WriteString("No pull request is selected.\n")
		} else {
			out.WriteString(accent.Render(fmt.Sprintf("%s#%d  %s", pr.Repository, pr.Number, pr.Title)))
			out.WriteString("\n")
			out.WriteString(muted.Render(fmt.Sprintf("By @%s · Checks: %s · Updated %s", pr.User.Login, pr.CheckState, age(pr.UpdatedAt))))
			out.WriteString("\n\n")
			if m.diffMode {
				out.WriteString(m.viewport.View())
				out.WriteString("\n")
				out.WriteString(muted.Render("esc: back to details  ·  ↑/↓ or pgup/pgdn: scroll"))
			} else {
				out.WriteString("Open the patch with d, or open this pull request in your browser with o.\n\n")
				for _, label := range pr.Labels {
					out.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Render("[" + label.Name + "] "))
				}
				out.WriteString("\n\n")
				out.WriteString(muted.Render("d: diff  ·  o: browser  ·  a: approve  ·  x: request changes  ·  c: comment  ·  esc: back"))
			}
		}
	} else {
		out.WriteString(m.list.View())
		out.WriteString("\n")
		out.WriteString(muted.Render("enter: details  ·  o: browser  ·  ctrl+r: refresh  ·  tab: switch queue  ·  q: quit"))
	}

	if m.diffLoading {
		out.WriteString("\n" + muted.Render("Loading diff…"))
	}
	if m.inputMode != noInput {
		out.WriteString("\n\n" + m.input.View() + "\n" + muted.Render("enter: submit review  ·  esc: cancel"))
	}
	if m.confirm != "" {
		out.WriteString("\n\n" + accent.Render(m.confirm))
	}
	if m.err != "" {
		out.WriteString("\n\n" + bad.Render("Error: "+m.err))
	}
	if m.status != "" {
		style := muted
		if strings.Contains(m.status, "success") {
			style = good
		}
		out.WriteString("\n" + style.Render(m.status))
	}
	return out.String()
}

func age(value time.Time) string {
	if value.IsZero() {
		return "unknown"
	}
	d := time.Since(value)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

func colorizeDiff(diff string) string {
	lines := strings.Split(diff, "\n")
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			lines[i] = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render(line)
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			lines[i] = lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Render(line)
		case strings.HasPrefix(line, "@@"):
			lines[i] = lipgloss.NewStyle().Foreground(lipgloss.Color("81")).Render(line)
		}
	}
	return strings.Join(lines, "\n")
}
