package tui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/utils"
)

// sandboxListColumns are the columns of the sandbox list, in the order
// SandboxListRow gives their values.
var sandboxListColumns = []tableColumn{
	{title: "ID", width: 22},
	{title: "Name", width: 20},
	{title: "Status", width: 10, render: formatSandboxStatus},
	{title: "Disk", width: 8},
	{title: "GPU", width: 12},
	{title: "vCPUs", width: 8},
	{title: "RAM", width: 8},
	{title: "Expires", width: 22},
}

// SandboxListRow returns a sandbox's value for each column of the sandbox
// list: ID, name, status, disk, GPU, vCPUs, RAM and expiry.
func SandboxListRow(sandbox api.Sandbox) []string {
	name := sandbox.Name
	if name == "" || name == sandbox.ID {
		name = "-"
	}
	gpu := "-"
	if sandbox.Spec.GPUType != "" {
		gpu = fmt.Sprintf("%dx%s", sandbox.Spec.GPUCount, sandbox.Spec.GPUType)
	}
	return []string{
		sandbox.ID,
		name,
		sandbox.Status,
		fmt.Sprintf("%dGiB", sandbox.Spec.StorageGiB),
		gpu,
		fmt.Sprint(sandbox.Spec.CPUCount),
		fmt.Sprintf("%dGiB", sandbox.Spec.MemoryGiB),
		utils.FormatSandboxExpiry(sandbox),
	}
}

func formatSandboxStatus(status string, width int) string {
	var style lipgloss.Style
	switch status {
	case api.SandboxStatusReady:
		style = SuccessStyle()
	case api.SandboxStatusCreated:
		style = WarningStyle()
	case api.SandboxStatusFailed:
		style = ErrorStyle()
	default:
		style = lipgloss.NewStyle()
	}
	return style.Render(truncate(status, width))
}

// sandboxListModel is the sandbox counterpart of statusModel: the same table,
// refreshed while monitoring, without the instance progress sections.
type sandboxListModel struct {
	fetch      func() ([]api.Sandbox, error)
	sandboxes  []api.Sandbox
	monitoring bool
	lastUpdate time.Time
	quitting   bool
	spinner    spinner.Model
	err        error

	refreshErr  error
	nextRetryAt time.Time

	startingSince  time.Time
	emptyStartedAt time.Time

	styles   statusStyles
	width    int
	height   int
	overflow bool
}

type sandboxesMsg struct {
	sandboxes []api.Sandbox
	err       error
}

func newSandboxListModel(fetch func() ([]api.Sandbox, error), monitoring bool, sandboxes []api.Sandbox) sandboxListModel {
	m := sandboxListModel{
		fetch:      fetch,
		monitoring: monitoring,
		sandboxes:  sandboxes,
		lastUpdate: time.Now(),
		spinner:    NewPrimarySpinner(),
		styles:     newStatusStyles(),
	}
	m.trackPollState()
	return m
}

// trackPollState records since when a sandbox has been starting and since when
// the list has been empty, which set how often the list is refreshed.
func (m *sandboxListModel) trackPollState() {
	starting := false
	for _, sandbox := range m.sandboxes {
		if sandbox.Status == api.SandboxStatusCreated {
			starting = true
			break
		}
	}
	switch {
	case !starting:
		m.startingSince = time.Time{}
	case m.startingSince.IsZero():
		m.startingSince = time.Now()
	}
	switch {
	case len(m.sandboxes) > 0:
		m.emptyStartedAt = time.Time{}
	case m.emptyStartedAt.IsZero():
		m.emptyStartedAt = time.Now()
	}
}

func (m sandboxListModel) nextPollDelay() time.Duration {
	if len(m.sandboxes) == 0 {
		return nextEmptyPollDelay(m.emptyStartedAt)
	}
	if !m.startingSince.IsZero() {
		return nextInstancePollDelay(time.Since(m.startingSince))
	}
	return 60 * time.Second
}

func (m sandboxListModel) fetchCmd() tea.Cmd {
	return func() tea.Msg {
		sandboxes, err := m.fetch()
		return sandboxesMsg{sandboxes: sandboxes, err: err}
	}
}

func (m sandboxListModel) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, tickAfter(m.nextPollDelay()))
}

func (m sandboxListModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.quitting {
		return m, tea.Quit
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.stopForOverflow() {
			return m, deferQuit()
		}
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "Q", "esc", "ctrl+c":
			m.quitting = true
			return m, deferQuit()
		}

	case tickMsg:
		return m, m.fetchCmd()

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case sandboxesMsg:
		if msg.err != nil {
			if delay, ok := refreshRetryDelay(msg.err, m.nextPollDelay()); ok {
				m.refreshErr = msg.err
				m.nextRetryAt = time.Now().Add(delay)
				return m, tickAfter(delay)
			}
			m.err = msg.err
			m.quitting = true
			return m, deferQuit()
		}
		m.sandboxes = msg.sandboxes
		m.lastUpdate = time.Now()
		m.refreshErr = nil
		m.nextRetryAt = time.Time{}
		m.trackPollState()
		if m.stopForOverflow() {
			return m, deferQuit()
		}
		return m, tickAfter(m.nextPollDelay())
	}

	return m, nil
}

// Finish with a full static listing if a resize or refresh makes monitoring
// too tall. Bubble Tea would otherwise clip the first sandboxes off screen.
func (m *sandboxListModel) stopForOverflow() bool {
	if m.monitoring && m.height > 0 && lipgloss.Height(m.View()) >= m.height {
		m.monitoring, m.quitting, m.overflow = false, true, true
		return true
	}
	return false
}

func (m sandboxListModel) View() string {
	if m.overflow {
		return "" // Clear the live view; RunSandboxList prints the complete list.
	}
	var b strings.Builder

	if len(m.sandboxes) == 0 {
		b.WriteString(warningStyleTUI.Render("⚠ No sandboxes found. Use 'tnr sandbox create' to create a sandbox."))
	} else {
		rows := make([][]string, len(m.sandboxes))
		for i, sandbox := range m.sandboxes {
			rows[i] = SandboxListRow(sandbox)
		}
		columns := append([]tableColumn(nil), sandboxListColumns...)
		tableWidth := 0
		for i := range columns {
			if i != 1 { // Labels may be abbreviated; identities and resources may not.
				for _, row := range rows {
					columns[i].width = max(columns[i].width, lipgloss.Width(row[i])+m.styles.cell.GetHorizontalFrameSize())
				}
			}
			tableWidth += columns[i].width + 2
		}
		if m.width > 0 && m.width < tableWidth {
			// Cards keep every field visible instead of clipping the right-hand
			// columns. Wrap values so even long names remain readable.
			for _, row := range rows {
				lines := []string{
					"ID: " + row[0] + "  Name: " + row[1],
					"Status: " + row[2] + "  GPU: " + row[4] + "  vCPUs: " + row[5],
					"Disk: " + row[3] + "  RAM: " + row[6] + "  Expires: " + row[7],
				}
				for _, line := range lines {
					b.WriteString(lipgloss.NewStyle().Width(m.width).Render(line))
					b.WriteString("\n")
				}
				b.WriteString("\n")
			}
		} else {
			b.WriteString(m.styles.table(columns, rows))
		}
	}
	b.WriteString("\n")

	updated := "Last updated: " + m.lastUpdate.Format("15:04:05")
	if m.quitting || !m.monitoring {
		b.WriteString(m.styles.timestamp.Render(updated))
		b.WriteString("\n")
		return b.String()
	}

	if m.refreshErr != nil && !m.nextRetryAt.IsZero() {
		b.WriteString(warningStyleTUI.Render(statusRefreshErrorMessage("sandboxes", m.refreshErr, m.nextRetryAt)))
		b.WriteString("\n")
	}
	if len(m.sandboxes) == 0 {
		updated += "; checking every " + formatDuration(nextEmptyPollDelay(m.emptyStartedAt))
	}
	b.WriteString(m.styles.timestamp.Render(updated))
	b.WriteString("  ")
	b.WriteString(m.spinner.View())
	b.WriteString("\n\n")
	b.WriteString(helpStyleTUI.Render("Press 'Q' to cancel monitoring\n"))
	return b.String()
}

// RunSandboxList shows sandboxes in the table 'tnr status' uses for instances.
// When monitoring it calls fetch to refresh the table until the user quits,
// and returns the error of a refresh that cannot be retried. A table taller
// than the terminal is printed once instead, because a live view would cut
// off its top rows.
func RunSandboxList(fetch func() ([]api.Sandbox, error), monitoring bool, sandboxes []api.Sandbox) error {
	InitCommonStyles(os.Stdout)

	m := newSandboxListModel(fetch, monitoring, sandboxes)
	if width, height, err := term.GetSize(int(os.Stdout.Fd())); err == nil {
		m.width, m.height = width, height
	}
	if m.monitoring && m.height > 0 && lipgloss.Height(m.View()) >= m.height {
		m.monitoring = false
	}
	if !m.monitoring {
		_, err := fmt.Fprint(os.Stdout, m.View())
		return err
	}

	finalModel, err := RunProgram(NewProgram(m, tea.WithOutput(os.Stdout)))
	if err != nil {
		return fmt.Errorf("error running sandbox list TUI: %w", err)
	}
	if final, ok := finalModel.(sandboxListModel); ok {
		if final.overflow {
			final.overflow = false
			_, err := fmt.Fprint(os.Stdout, final.View())
			return err
		}
		return final.err
	}
	return nil
}
