package tui

import (
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Thunder-Compute/thunder-cli/api"
)

// sandboxSelectModel is the single-choice list behind the sandbox picker and
// the termination confirmation.
type sandboxSelectModel struct {
	title    string
	prompt   string
	warning  string
	options  []string
	danger   int
	cursor   int
	chosen   int
	quitting bool
	styles   PanelStyles
}

func (m sandboxSelectModel) Init() tea.Cmd { return nil }

func (m sandboxSelectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "q", "Q", "esc", "ctrl+c":
		m.quitting = true
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.options)-1 {
			m.cursor++
		}
	case "enter":
		m.chosen = m.cursor
		return m, tea.Quit
	}
	return m, nil
}

func (m sandboxSelectModel) View() string {
	if m.quitting || m.chosen >= 0 {
		return ""
	}
	var s strings.Builder
	s.WriteString(m.styles.Title.Render("⚡ " + m.title))
	s.WriteString("\n")
	if m.warning != "" {
		s.WriteString(WarningBoxStyle().MarginBottom(1).Render(m.warning))
		s.WriteString("\n\n")
	}
	s.WriteString(m.prompt + "\n\n")
	for i, option := range m.options {
		cursor := "  "
		if m.cursor == i {
			cursor = m.styles.Cursor.Render("▶ ")
			option = m.styles.Selected.Render(option)
		}
		if i == m.danger {
			option = ErrorStyle().Render(option)
		}
		s.WriteString(cursor + option + "\n")
	}
	s.WriteString("\n")
	s.WriteString(m.styles.Help.Render("↑/↓: Navigate  Enter: Select  Esc/Q: Quit\n"))
	return s.String()
}

// runSandboxSelect returns the index chosen, ErrCancelled when the user quits
// with Q or Esc, or context.Canceled after Ctrl+C or a signal.
func runSandboxSelect(m sandboxSelectModel) (int, error) {
	InitCommonStyles(os.Stdout)
	m.styles = NewPanelStyles()
	m.chosen = -1
	finalModel, err := RunProgram(NewProgram(m))
	if err != nil {
		return -1, err
	}
	result, ok := finalModel.(sandboxSelectModel)
	if !ok {
		return -1, fmt.Errorf("unexpected model type")
	}
	if result.quitting || result.chosen < 0 {
		return -1, ErrCancelled
	}
	return result.chosen, nil
}

// RunSandboxPicker asks the user to choose one of sandboxes.
func RunSandboxPicker(title string, sandboxes []api.Sandbox) (*api.Sandbox, error) {
	options := make([]string, len(sandboxes))
	for i, sandbox := range sandboxes {
		label := sandbox.ID
		if sandbox.Name != "" && sandbox.Name != sandbox.ID {
			label += " (" + sandbox.Name + ")"
		}
		options[i] = fmt.Sprintf("%s  %s  %s", label, sandbox.Status, sandbox.Spec.Summary())
	}
	index, err := runSandboxSelect(sandboxSelectModel{title: title, prompt: "Select a sandbox:", options: options, danger: -1})
	if err != nil {
		return nil, err
	}
	return &sandboxes[index], nil
}

// ConfirmSandboxTerminate asks the user to confirm terminating the sandbox described
// by label. Declining returns ErrCancelled.
func ConfirmSandboxTerminate(label string) error {
	index, err := runSandboxSelect(sandboxSelectModel{
		title:   "Terminate Sandbox",
		warning: "Terminating a sandbox is immediate and cannot be undone.",
		prompt:  "Terminate " + label + "?",
		options: []string{"✓ Yes, terminate sandbox", "✗ No, cancel"},
		danger:  0,
	})
	if err != nil {
		return err
	}
	if index != 0 {
		return ErrCancelled
	}
	return nil
}
