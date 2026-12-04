package tui

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Thunder-Compute/thunder-cli/api"
	"github.com/Thunder-Compute/thunder-cli/tui/theme"
	"github.com/Thunder-Compute/thunder-cli/utils"
)

const (
	provisioningExpectedDuration = 10 * time.Minute
	emptyPollInterval            = 60 * time.Second
	emptyPollBackoffAfter        = 2 * time.Hour
	emptyPollBackoffInterval     = 5 * time.Minute
)

type statusStyles struct {
	header       lipgloss.Style
	running      lipgloss.Style
	starting     lipgloss.Style
	restoring    lipgloss.Style
	migrating    lipgloss.Style
	deleting     lipgloss.Style
	provisioning lipgloss.Style
	cell         lipgloss.Style
	timestamp    lipgloss.Style
}

func newStatusStyles() statusStyles {
	return statusStyles{
		// Bold on the terminal's default foreground, not the primary blue: the
		// column titles have to be readable, and blue text disappears on blue
		// backgrounds like the Windows PowerShell default.
		header:       LabelStyle().Padding(0, 1),
		running:      SuccessStyle(),
		starting:     WarningStyle(),
		restoring:    WarningStyle(),
		migrating:    WarningStyle(),
		deleting:     ErrorStyle(),
		provisioning: WarningStyle(),
		cell:         theme.Body().Padding(0, 1),
		timestamp:    HelpStyle(),
	}
}

type statusModel struct {
	instances    []api.Instance
	client       *api.Client
	monitoring   bool
	verbose      bool
	lastUpdate   time.Time
	quitting     bool
	spinner      spinner.Model
	err          error
	refreshErr   error
	nextRetryAt  time.Time
	done         bool
	cancelled    bool
	progressBars map[string]progress.Model

	transitionStartedAt time.Time
	emptyStartedAt      time.Time

	styles statusStyles
}

type tickMsg time.Time

type instancesMsg struct {
	instances []api.Instance
	err       error
}

func newStatusModel(client *api.Client, monitoring bool, instances []api.Instance, verbose bool) statusModel {
	s := NewPrimarySpinner()

	m := statusModel{
		client:       client,
		monitoring:   monitoring,
		verbose:      verbose,
		instances:    instances,
		lastUpdate:   time.Now(),
		spinner:      s,
		progressBars: make(map[string]progress.Model),
		styles:       newStatusStyles(),
	}
	if hasTransitionalInstance(instances) {
		m.transitionStartedAt = time.Now()
	}
	if monitoring && len(instances) == 0 {
		m.emptyStartedAt = time.Now()
	}
	return m
}

func (m statusModel) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spinner.Tick}
	if m.monitoring {
		cmds = append(cmds, m.tickCmd())
	}
	return tea.Batch(cmds...)
}

// hasTransitionalInstance lists the settled states rather than the in-progress
// ones, so a status the server adds later is polled quickly without a CLI
// release. An empty or unrecognised status is not known to be settled, so it
// counts as transitional too; the poll backoff bounds the cost if it sticks.
func hasTransitionalInstance(instances []api.Instance) bool {
	for _, inst := range instances {
		switch inst.Status {
		case "RUNNING", "STOPPED", "FAILED":
		default:
			return true
		}
	}
	return false
}

// instanceStatusesChanged reports whether any instance changed status, appeared
// or disappeared, so the poll backoff can restart for the next phase of an
// operation instead of continuing from when the first phase began.
func instanceStatusesChanged(prev, next []api.Instance) bool {
	if len(prev) != len(next) {
		return true
	}
	prevStatus := make(map[string]string, len(prev))
	for _, inst := range prev {
		prevStatus[inst.ID] = inst.Status
	}
	for _, inst := range next {
		if status, ok := prevStatus[inst.ID]; !ok || status != inst.Status {
			return true
		}
	}
	return false
}

func nextInstancePollDelay(transitionAge time.Duration) time.Duration {
	switch {
	case transitionAge < 2*time.Minute:
		return 1 * time.Second
	case transitionAge < 10*time.Minute:
		return 10 * time.Second
	case transitionAge < time.Hour:
		return 30 * time.Second
	case transitionAge < 2*time.Hour:
		return 60 * time.Second
	default:
		return 5 * time.Minute
	}
}

func nextEmptyPollDelay(emptyStartedAt time.Time) time.Duration {
	if emptyStartedAt.IsZero() || time.Since(emptyStartedAt) < emptyPollBackoffAfter {
		return emptyPollInterval
	}
	return emptyPollBackoffInterval
}

func (m statusModel) nextStatusPollDelay() time.Duration {
	if len(m.instances) == 0 {
		return nextEmptyPollDelay(m.emptyStartedAt)
	}
	if !m.transitionStartedAt.IsZero() {
		return nextInstancePollDelay(time.Since(m.transitionStartedAt))
	}
	return 60 * time.Second
}

func tickAfter(delay time.Duration) tea.Cmd {
	if delay < time.Second {
		delay = time.Second
	}
	return tea.Tick(delay, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m statusModel) tickCmd() tea.Cmd {
	return tickAfter(m.nextStatusPollDelay())
}

func fetchInstancesCmd(client *api.Client) tea.Cmd {
	return func() tea.Msg {
		instances, err := client.ListInstances()
		return instancesMsg{instances: instances, err: err}
	}
}

func (m statusModel) statusRefreshRetryDelay(err error) (time.Duration, bool) {
	return refreshRetryDelay(err, m.nextStatusPollDelay())
}

// refreshRetryDelay reports how long a monitor waits before refreshing again
// after err, given the delay its next poll would have had. It reports false
// for an error that retrying cannot fix.
func refreshRetryDelay(err error, pollDelay time.Duration) (time.Duration, bool) {
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.StatusCode == http.StatusTooManyRequests:
			if apiErr.HasRetryAfter {
				return apiErr.RetryAfter, true
			}
			return 60 * time.Second, true
		case apiErr.StatusCode >= 500:
			return pollDelay, true
		default:
			return 0, false
		}
	}

	if errors.Is(err, api.ErrTransport) {
		return pollDelay, true
	}

	return 0, false
}

func formatDuration(delay time.Duration) string {
	if delay <= 0 {
		return "now"
	}

	seconds := int((delay + time.Second - 1) / time.Second)
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}

	minutes := seconds / 60
	if minutes >= 60 {
		return fmt.Sprintf("%dh %02dm", minutes/60, minutes%60)
	}
	remainingSeconds := seconds % 60
	if remainingSeconds == 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	return fmt.Sprintf("%dm %02ds", minutes, remainingSeconds)
}

// statusRefreshErrorMessage explains a failed refresh of the listed resources
// ("instances" or "sandboxes") that will be retried at retryAt.
func statusRefreshErrorMessage(resources string, err error, retryAt time.Time) string {
	delay := time.Until(retryAt)
	var apiErr *api.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusTooManyRequests {
		return fmt.Sprintf("Refresh rate-limited. Retrying in %s.", formatDuration(delay))
	}
	return fmt.Sprintf("Failed to refresh %s. Retrying in %s.", resources, formatDuration(delay))
}

func (m statusModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.quitting {
		return m, tea.Quit
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "Q", "esc", "ctrl+c":
			m.cancelled = true
			m.quitting = true
			m.monitoring = false
			return m, deferQuit()
		}

	case quitNow:
		return m, tea.Quit

	case tickMsg:
		if m.monitoring {
			return m, fetchInstancesCmd(m.client)
		}

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case instancesMsg:
		if msg.err != nil {
			if m.monitoring {
				if delay, ok := m.statusRefreshRetryDelay(msg.err); ok {
					m.refreshErr = msg.err
					m.nextRetryAt = time.Now().Add(delay)
					return m, tickAfter(delay)
				}
			}
			m.err = msg.err
			m.monitoring = false
			m.quitting = true
			return m, deferQuit()
		}
		statusesChanged := instanceStatusesChanged(m.instances, msg.instances)
		m.instances = msg.instances
		m.lastUpdate = time.Now()
		m.refreshErr = nil
		m.nextRetryAt = time.Time{}

		if len(m.instances) == 0 {
			m.transitionStartedAt = time.Time{}
			if m.monitoring {
				if m.emptyStartedAt.IsZero() {
					m.emptyStartedAt = time.Now()
				}
				return m, m.tickCmd()
			}
			m.quitting = true
			return m, deferQuit()
		}

		m.emptyStartedAt = time.Time{}

		if hasTransitionalInstance(m.instances) {
			if m.transitionStartedAt.IsZero() {
				m.transitionStartedAt = time.Now()
			} else if reentry := time.Now().Add(-2 * time.Minute); statusesChanged && m.transitionStartedAt.Before(reentry) {
				// Re-enter the 10s tier rather than the 1s burst: a status that
				// keeps changing then costs at most one request per 10s against
				// the org's shared list rate limit.
				m.transitionStartedAt = reentry
			}
		} else {
			m.transitionStartedAt = time.Time{}
		}

		if !m.monitoring {
			m.quitting = true
			return m, deferQuit()
		}

		return m, m.tickCmd()
	}

	return m, nil
}

func (m statusModel) View() string {
	if m.err != nil {
		return errorStyleTUI.Render(fmt.Sprintf("✗ Error: %v\n", m.err))
	}

	var b strings.Builder

	b.WriteString(m.renderTable())
	b.WriteString("\n")

	// Render provisioning progress section
	provisioningSection := m.renderProvisioningSection()
	if provisioningSection != "" {
		b.WriteString(provisioningSection)
	}

	b.WriteString(m.renderBuildingSection())

	// Render restoring progress section
	restoringSection := m.renderRestoringSection()
	if restoringSection != "" {
		b.WriteString(restoringSection)
	}

	// Render migrating progress section
	migratingSection := m.renderMigratingSection()
	if migratingSection != "" {
		b.WriteString(migratingSection)
	}

	// Render recent events section
	eventsSection := m.renderEventsSection()
	if eventsSection != "" {
		b.WriteString(eventsSection)
	}

	if m.quitting {
		timestamp := m.lastUpdate.Format("15:04:05")
		b.WriteString(m.styles.timestamp.Render(fmt.Sprintf("Last updated: %s", timestamp)))
		b.WriteString("\n")
		return b.String()
	}

	if m.refreshErr != nil && !m.nextRetryAt.IsZero() {
		b.WriteString(warningStyleTUI.Render(statusRefreshErrorMessage("instances", m.refreshErr, m.nextRetryAt)))
		b.WriteString("\n")
	}

	if m.monitoring {
		ts := m.lastUpdate.Format("15:04:05")
		statusText := fmt.Sprintf("Last updated: %s", ts)
		if len(m.instances) == 0 {
			statusText = fmt.Sprintf("Last updated: %s; checking every %s", ts, formatDuration(nextEmptyPollDelay(m.emptyStartedAt)))
		}
		b.WriteString(m.styles.timestamp.Render(statusText))
		b.WriteString("  ")
		b.WriteString(m.spinner.View())
		b.WriteString("\n")
	}

	if m.err != nil {
		b.WriteString(errorStyleTUI.Render(fmt.Sprintf("✗ Error: %v\n", m.err)))
	}
	if m.cancelled {
		b.WriteString(warningStyleTUI.Render("⚠ Cancelled\n"))
	}
	if m.done {
		b.WriteString(successStyle.Render("✓ Done\n"))
	}

	// Check if any instance is restoring and show informational message
	hasRestoring := false
	for _, instance := range m.instances {
		if instance.Status == "RESTORING" {
			hasRestoring = true
			break
		}
	}
	if hasRestoring {
		b.WriteString(theme.Body().Render("ℹ Restoring from a snapshot may take about 10 minutes for every 100GB of data\n"))
	}

	b.WriteString("\n")
	if m.quitting {
		b.WriteString(helpStyleTUI.Render("Closing...\n"))
	} else if m.monitoring {
		b.WriteString(helpStyleTUI.Render("Press 'Q' to cancel monitoring\n"))
	} else {
		b.WriteString(helpStyleTUI.Render("Press 'Q' to close\n"))
	}

	return b.String()
}

func (m statusModel) renderTable() string {
	if len(m.instances) == 0 {
		return warningStyleTUI.Render("⚠ No instances found. Use 'tnr create' to create a Thunder Compute instance.")
	}

	instances := m.instances
	if len(instances) > 1 {
		sortedInstances := make([]api.Instance, len(instances))
		copy(sortedInstances, instances)
		sort.Slice(sortedInstances, func(i, j int) bool {
			return sortedInstances[i].ID < sortedInstances[j].ID
		})
		instances = sortedInstances
	}

	idWidth := 4
	rows := make([][]string, len(instances))
	for i, instance := range instances {
		idWidth = max(idWidth, lipgloss.Width(instance.ID)+m.styles.cell.GetHorizontalFrameSize())
		rows[i] = []string{
			instance.ID,
			instance.UUID,
			instance.Status,
			instance.GetIP(),
			fmt.Sprintf("%dGB", instance.Storage),
			fmt.Sprintf("%sx%s", instance.NumGPUs, utils.FormatGPUType(instance.GPUType)),
			instance.CPUCores,
			fmt.Sprintf("%sGB", instance.Memory),
			utils.Capitalize(instance.Template),
		}
	}
	return m.styles.table([]tableColumn{
		{title: "ID", width: idWidth},
		{title: "UUID", width: 15},
		{title: "Status", width: 14, render: m.formatStatus},
		{title: "Address", width: 18},
		{title: "Disk", width: 8},
		{title: "GPU", width: 14},
		{title: "vCPUs", width: 8},
		{title: "RAM", width: 8},
		{title: "Template", width: 18},
	}, rows)
}

// tableColumn is one column of a status table. width includes the cell
// padding. render, when set, formats a cell's value to the width left inside
// the padding, in place of plain truncation.
type tableColumn struct {
	title  string
	width  int
	render func(value string, width int) string
}

// table lays out the header, a rule and one line per row, each row holding
// one value per column.
func (s statusStyles) table(columns []tableColumn, rows [][]string) string {
	var b strings.Builder
	for _, column := range columns {
		b.WriteString(s.header.Width(column.width).Render(column.title))
	}
	b.WriteString("\n")
	for _, column := range columns {
		b.WriteString(strings.Repeat("─", column.width+2))
	}
	b.WriteString("\n")
	for _, row := range rows {
		for i, column := range columns {
			render := column.render
			if render == nil {
				render = truncate
			}
			// A value wider than the space inside the padding would wrap onto
			// a second line.
			b.WriteString(s.cell.Width(column.width).Render(render(row[i], column.width-s.cell.GetHorizontalFrameSize())))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (m statusModel) formatStatus(status string, width int) string {
	var style lipgloss.Style
	switch status {
	case "RUNNING":
		style = m.styles.running
	case "STARTING", "STOPPING", "SNAPPING":
		style = m.styles.starting
	case "BUILDING", "RESTORING":
		style = m.styles.restoring
	case "MIGRATING":
		style = m.styles.migrating
	case "DELETING", "FAILED", "UNREACHABLE":
		style = m.styles.deleting
	case "PROVISIONING":
		style = m.styles.provisioning
	default:
		style = lipgloss.NewStyle()
	}
	return style.Render(truncate(status, width))
}

func (m *statusModel) ensureProgressBar(gpuType string) {
	if _, exists := m.progressBars[gpuType]; !exists {
		p := progress.New(
			progress.WithSolidFill("#FFA500"),
			progress.WithWidth(70),
		)
		m.progressBars[gpuType] = p
	}
}

func (m *statusModel) renderProvisioningSection() string {
	// Group instances with PROVISIONING status by GPU type
	instancesByGPU := make(map[string][]api.Instance)
	for _, instance := range m.instances {
		if instance.Status == "PROVISIONING" && !instance.ProvisioningTime.IsZero() {
			instancesByGPU[instance.GPUType] = append(instancesByGPU[instance.GPUType], instance)
		}
	}

	if len(instancesByGPU) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(LabelStyle().Render("Provisioning Instances:"))
	b.WriteString("\n\n")

	gpuTypes := make([]string, 0, len(instancesByGPU))
	for gpuType := range instancesByGPU {
		gpuTypes = append(gpuTypes, gpuType)
	}
	sort.Strings(gpuTypes)

	for _, gpuType := range gpuTypes {
		instances := instancesByGPU[gpuType]
		m.ensureProgressBar(gpuType)
		progressBar := m.progressBars[gpuType]

		// Use the earliest provisioning time from all instances of this GPU type
		earliestTime := instances[0].ProvisioningTime
		for _, instance := range instances[1:] {
			if instance.ProvisioningTime.Before(earliestTime) {
				earliestTime = instance.ProvisioningTime
			}
		}

		// Calculate progress using the GetProgress method
		progressPercent := utils.GetProgress(earliestTime, provisioningExpectedDuration)

		// Build comma-separated list of instance names
		var names []string
		for _, instance := range instances {
			names = append(names, instance.Name)
		}
		instanceList := strings.Join(names, ", ")

		// Render instance names (grey, unbolded)
		b.WriteString(fmt.Sprintf("  %s\n", SubtleTextStyle().Render(instanceList)))

		// Render progress bar
		b.WriteString(fmt.Sprintf("  %s\n", progressBar.ViewAs(progressPercent)))

		b.WriteString(m.styles.timestamp.Render(progressEstimateMessage(provisioningExpectedDuration, time.Since(earliestTime))))
		b.WriteString("\n\n")
	}

	return b.String()
}

func restorationExpectedDuration(instance api.Instance) time.Duration {
	if instance.SnapshotSizeGB > 0 {
		return utils.EstimateInstanceRestorationDurationGB(instance.SnapshotSizeGB)
	}
	return utils.EstimateInstanceRestorationDurationGB(instance.Storage)
}

func (m *statusModel) renderBuildingSection() string {
	return m.renderTimedInstanceSection("BUILDING", "Building Instance Images:", func(api.Instance) time.Duration { return 15 * time.Minute })
}

func (m *statusModel) renderRestoringSection() string {
	return m.renderTimedInstanceSection("RESTORING", "Restoring Instances:", restorationExpectedDuration)
}

func (m *statusModel) renderMigratingSection() string {
	return m.renderTimedInstanceSection("MIGRATING", "Migrating Instances:", func(instance api.Instance) time.Duration {
		return utils.EstimateInstanceMigrationDuration(instance.Storage)
	})
}

func (m *statusModel) renderTimedInstanceSection(status, label string, duration func(api.Instance) time.Duration) string {
	var b strings.Builder
	for _, instance := range m.instances {
		if instance.Status != status || instance.ProgressStartedAt.IsZero() {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("\n" + LabelStyle().Render(label) + "\n\n")
		}
		key := strings.ToLower(status) + "-" + instance.ID
		m.ensureProgressBar(key)
		expected := duration(instance)
		percent := utils.GetProgress(instance.ProgressStartedAt, expected)
		b.WriteString(fmt.Sprintf("  %s\n", SubtleTextStyle().Render(instance.Name)))
		b.WriteString(fmt.Sprintf("  %s\n", m.progressBars[key].ViewAs(percent)))
		b.WriteString(m.styles.timestamp.Render(progressEstimateMessage(expected, time.Since(instance.ProgressStartedAt))))
		b.WriteString("\n\n")
	}
	return b.String()
}

// progressEstimateMessage switches to a ticking elapsed time once the estimate
// has passed; "~1 min remaining" shown indefinitely reads as a frozen screen.
func progressEstimateMessage(expected, elapsed time.Duration) string {
	if elapsed > expected {
		return fmt.Sprintf("  Taking longer than expected (elapsed %s)", formatDuration(elapsed))
	}
	remainingMinutes := max(1, int((expected - elapsed).Minutes()))
	return fmt.Sprintf("  ~%d min total, ~%d min remaining", int(expected.Minutes()), remainingMinutes)
}

func (m *statusModel) renderEventsSection() string {
	// Collect instances with recent events
	type instanceEvent struct {
		id        string
		name      string
		reason    string
		message   string
		timestamp time.Time
	}

	var events []instanceEvent
	for _, instance := range m.instances {
		if instance.LastRestart == nil {
			continue
		}
		if !m.verbose && time.Since(instance.LastRestart.Timestamp) > time.Hour {
			continue
		}
		events = append(events, instanceEvent{
			id:        instance.ID,
			name:      instance.Name,
			reason:    instance.LastRestart.Reason,
			message:   instance.LastRestart.Message,
			timestamp: instance.LastRestart.Timestamp,
		})
	}

	if len(events) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(SubtleTextStyle().Bold(true).Render("Recent Events:"))
	b.WriteString("\n\n")

	for _, ev := range events {
		ts := ev.timestamp.Local().Format("2006-01-02_15:04:05.0000")
		b.WriteString(fmt.Sprintf("  %s\n", SubtleTextStyle().Render(ev.name)))
		b.WriteString(fmt.Sprintf("  %s\n",
			SubtleTextStyle().Render(fmt.Sprintf("[%s]: %s — %s", ts, ev.reason, ev.message)),
		))
		b.WriteString("\n")
	}

	return b.String()
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

func RunStatus(client *api.Client, monitoring bool, instances []api.Instance, verbose bool) error {
	InitCommonStyles(os.Stdout)

	m := newStatusModel(client, monitoring, instances, verbose)
	if !monitoring {
		m.quitting = true
		_, err := fmt.Fprint(os.Stdout, m.View())
		return err
	}

	p := NewProgram(
		m,
		tea.WithOutput(os.Stdout),
	)

	disableResizeSignal()

	if _, err := RunProgram(p); err != nil {
		return fmt.Errorf("error running status TUI: %w", err)
	}

	return nil
}
