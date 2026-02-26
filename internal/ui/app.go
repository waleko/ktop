package ui

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strings"
	"time"

	"github.com/waleko/ktop/internal/k8s"
	"github.com/waleko/ktop/internal/model"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Messages
type tickMsg time.Time
type dataMsg struct {
	data model.ClusterData
	err  error
}
type logMsg struct {
	podName string
	content string
	err     error
}
type logRefreshMsg struct {
	content string
	err     error
}
type logTickMsg time.Time
type deleteResultMsg struct {
	deleted []string
	err     error
}

type viewMode int

const (
	viewJobs    viewMode = iota // RayJob table (primary)
	viewPods                    // All pods table
	viewJobPods                 // Pods for a specific RayJob
	viewLogs                    // Pod log viewer
	viewNSPicker
	viewConfirmKill
	viewConfirmKillPrefix
	viewDashboard
)

type tabType int

const (
	tabJobs tabType = iota
	tabPods
)

// AppModel is the root bubbletea model.
type AppModel struct {
	// data
	data model.ClusterData
	err  error

	// k8s
	fetcher   *k8s.Client
	namespace string
	allNS     bool

	// ui components
	jobTable    table.Model
	podTable    table.Model
	logViewport viewport.Model
	searchInput textinput.Model

	// ui state
	width  int
	height int
	mode   viewMode
	tab    tabType

	// search
	searching bool
	filter    string

	// sort
	sortCol int
	sortAsc bool

	// horizontal scroll (log view)
	logHScroll int

	// logs
	logPodName  string
	logPodNs    string
	logContent  string    // accumulated log text (not strings.Builder — must be copyable)
	logSince    time.Time // for incremental log fetches

	// namespace picker
	nsCursor int

	// kill confirmation
	killName   string
	killNS     string
	killPrefix string
	killCount  int

	// drill-down
	drillJobName    string
	drillJobNS      string
	drillCluster    string
	drillPods       []model.PodInfo

	// dashboard / port-forward
	dashboardURL string
	pfLocalPort  int
	pfCancel     context.CancelFunc

	// status flash message
	flashMsg  string
	flashTime time.Time

	// track selected items across refreshes
	selectedJob string
	selectedPod string
}

func NewAppModel(client *k8s.Client, namespace string) AppModel {
	allNS := namespace == ""
	return AppModel{
		fetcher:     client,
		namespace:   namespace,
		allNS:       allNS,
		jobTable:    newJobTable(80, 20, allNS),
		podTable:    newPodTable(80, 20, allNS),
		searchInput: newSearchInput(),
		mode:        viewJobs,
		tab:         tabJobs,
		sortAsc:     true,
	}
}

func (m AppModel) Init() tea.Cmd {
	return tea.Batch(fetchDataCmd(m.fetcher, m.namespace), tickCmd())
}

func (m AppModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		wasAtBottom := m.logViewport.AtBottom()
		oldOffset := m.logViewport.YOffset
		m.logViewport = newLogViewport(m.width, m.height)
		if m.mode == viewLogs && m.logContent != "" {
			m.logViewport.SetContent(m.logContent)
			if wasAtBottom {
				m.logViewport.GotoBottom()
			} else {
				m.logViewport.SetYOffset(oldOffset)
			}
		}
		m.rebuildTables()
		return m, nil

	case tea.KeyMsg:
		// Search mode intercepts all keys
		if m.searching {
			return m.handleSearchKeys(msg)
		}
		switch m.mode {
		case viewLogs:
			return m.handleLogKeys(msg)
		case viewNSPicker:
			return m.handleNSPickerKeys(msg)
		case viewConfirmKill, viewConfirmKillPrefix:
			return m.handleConfirmKeys(msg)
		case viewDashboard:
			return m.handleDashboardKeys(msg)
		case viewJobPods:
			return m.handleJobPodsKeys(msg)
		default:
			return m.handleMainKeys(msg)
		}

	case tickMsg:
		if m.flashMsg != "" && time.Since(m.flashTime) > 3*time.Second {
			m.flashMsg = ""
		}
		return m, tea.Batch(fetchDataCmd(m.fetcher, m.namespace), tickCmd())

	case dataMsg:
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		m.err = nil
		m.data = msg.data
		m.refreshTables()
		return m, nil

	case logMsg:
		if msg.err != nil {
			m.logViewport.SetContent(errorStyle.Render(fmt.Sprintf("Error fetching logs: %v", msg.err)))
			return m, nil
		}
		m.logContent = msg.content
		m.logViewport.SetContent(m.logContent)
		m.logViewport.GotoBottom()
		m.logSince = time.Now()
		return m, logTickCmd()

	case logTickMsg:
		if m.mode != viewLogs {
			return m, nil
		}
		return m, fetchLogsSinceCmd(m.fetcher, m.logPodNs, m.logPodName, m.logSince)

	case logRefreshMsg:
		if m.mode != viewLogs {
			return m, nil
		}
		if msg.err == nil && msg.content != "" {
			wasAtBottom := m.logViewport.AtBottom()
			m.logContent += msg.content
			m.logViewport.SetContent(m.logContent)
			if wasAtBottom {
				m.logViewport.GotoBottom()
			}
			m.logSince = time.Now()
		}
		return m, logTickCmd()

	case execDoneMsg:
		// Returned from kubectl exec — TUI resumes automatically
		if msg.err != nil {
			m.flashMsg = errorStyle.Render(fmt.Sprintf("exec: %v", msg.err))
			m.flashTime = time.Now()
		}
		return m, nil

	case portForwardMsg:
		if msg.err != nil {
			m.flashMsg = errorStyle.Render(fmt.Sprintf("Port-forward failed: %v", msg.err))
			m.flashTime = time.Now()
			m.mode = viewJobs
		} else {
			m.pfLocalPort = msg.localPort
			m.pfCancel = msg.cancel
		}
		return m, nil

	case jobPodsMsg:
		if msg.err != nil {
			m.flashMsg = errorStyle.Render(fmt.Sprintf("Failed to fetch job pods: %v", msg.err))
			m.flashTime = time.Now()
			m.mode = viewJobs
		} else {
			m.drillPods = msg.pods
			m.podTable = newPodTable(m.width, m.tableHeight(), false)
			m.podTable.SetRows(podRows(m.drillPods, false, m.filter))
		}
		return m, nil

	case deleteResultMsg:
		if msg.err != nil {
			m.flashMsg = errorStyle.Render(fmt.Sprintf("Delete failed: %v", msg.err))
		} else {
			m.flashMsg = greenStyle.Render(fmt.Sprintf("Deleted %d item(s)", len(msg.deleted)))
		}
		m.flashTime = time.Now()
		return m, fetchDataCmd(m.fetcher, m.namespace)
	}

	return m, nil
}

func (m AppModel) View() string {
	if m.width == 0 {
		return "Loading..."
	}

	switch m.mode {
	case viewLogs:
		header := renderLogHeader(m.logPodName, m.logViewport.AtBottom(), m.logHScroll)
		logView := hScrollView(m.logViewport.View(), m.logHScroll, m.width)
		return header + "\n" + logView
	case viewNSPicker:
		return m.renderNSPickerView()
	case viewDashboard:
		return m.renderWithDialog(m.renderDashboardDialog())
	case viewConfirmKill:
		return m.renderWithDialog(m.renderKillConfirm())
	case viewConfirmKillPrefix:
		return m.renderWithDialog(m.renderKillPrefixConfirm())
	}

	return m.renderMainView()
}

func (m AppModel) renderMainView() string {
	tabs := m.renderTabs()
	gpuPanel := renderGPUPanel(m.data, m.width)

	var tableView string
	if m.mode == viewJobPods {
		header := dimStyle.Render(fmt.Sprintf("  Pods for RayJob: %s  (esc to go back)", cyanStyle.Render(m.drillJobName)))
		tableView = header + "\n" + m.podTable.View()
	} else if m.tab == tabJobs {
		tableView = m.jobTable.View()
	} else {
		tableView = m.podTable.View()
	}

	statusBar := m.renderStatusBar()

	var searchBar string
	if m.searching {
		searchBar = m.searchInput.View()
	}

	parts := []string{tabs, gpuPanel, tableView}
	if searchBar != "" {
		parts = append(parts, searchBar)
	}
	parts = append(parts, statusBar)

	return lipgloss.JoinVertical(lipgloss.Left, parts...)
}

func (m AppModel) renderTabs() string {
	var jobsTab, podsTab string
	jobCount := len(m.data.RayJobs)
	podCount := len(m.data.Pods)

	jobsLabel := fmt.Sprintf("RayJobs (%d)", jobCount)
	podsLabel := fmt.Sprintf("Pods (%d)", podCount)

	if m.tab == tabJobs {
		jobsTab = tabActiveStyle.Render(jobsLabel)
		podsTab = tabInactiveStyle.Render(podsLabel)
	} else {
		jobsTab = tabInactiveStyle.Render(jobsLabel)
		podsTab = tabActiveStyle.Render(podsLabel)
	}

	return " " + jobsTab + " " + podsTab + " " + dimStyle.Render("(tab to switch)")
}

func (m AppModel) renderWithDialog(dialog string) string {
	main := m.renderMainView()
	mainLines := strings.Split(main, "\n")
	dialogLines := strings.Split(dialog, "\n")
	dialogWidth := lipgloss.Width(dialog)

	startRow := len(mainLines)/2 - len(dialogLines)/2
	startCol := m.width/2 - dialogWidth/2
	if startCol < 0 {
		startCol = 0
	}

	for i, dl := range dialogLines {
		row := startRow + i
		if row >= 0 && row < len(mainLines) {
			mainLines[row] = strings.Repeat(" ", startCol) + dl
		}
	}
	return strings.Join(mainLines, "\n")
}

// Key handlers

func (m AppModel) handleMainKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Quit):

		if m.pfCancel != nil {
			m.pfCancel()
		}
		return m, tea.Quit

	case key.Matches(msg, keys.Tab):
		if m.tab == tabJobs {
			m.tab = tabPods
			m.mode = viewPods
		} else {
			m.tab = tabJobs
			m.mode = viewJobs
		}
		m.filter = ""
		m.rebuildTables()
		return m, nil

	case key.Matches(msg, keys.Search):
		m.searching = true
		m.searchInput = newSearchInput()
		m.searchInput.SetValue(m.filter)
		return m, m.searchInput.Focus()

	case key.Matches(msg, keys.Sort):
		if m.tab == tabJobs {
			m.sortCol = (m.sortCol + 1) % len(sortColumnNames)
			m.flashMsg = dimStyle.Render(fmt.Sprintf("Sort: %s", sortColumnNames[m.sortCol]))
			m.flashTime = time.Now()
			m.refreshTables()
		}
		return m, nil

	case key.Matches(msg, keys.Enter):
		if m.tab == tabJobs {
			// Drill into RayJob pods
			job := m.selectedJobInfo()
			if job != nil && job.ClusterName != "" {
				m.mode = viewJobPods
				m.drillJobName = job.Name
				m.drillJobNS = job.Namespace
				m.drillCluster = job.ClusterName
				m.drillPods = nil
				m.podTable = newPodTable(m.width, m.tableHeight(), false)
				m.podTable.SetRows(nil) // clear table while loading
				return m, fetchJobPodsCmd(m.fetcher, job.Namespace, job.ClusterName, job.Name)
			}
		} else {
			// View pod logs
			pod := m.selectedPodInfo()
			if pod != nil {
				m.mode = viewLogs
				m.logPodName = pod.Name
				m.logPodNs = pod.Namespace
				m.logHScroll = 0
				m.logViewport = newLogViewport(m.width, m.height)
				m.logViewport.SetContent("Loading logs...")
				return m, fetchLogsCmd(m.fetcher, pod.Namespace, pod.Name)
			}
		}
		return m, nil

	case key.Matches(msg, keys.Logs):
		if m.tab == tabJobs {
			// View head pod logs for selected RayJob
			job := m.selectedJobInfo()
			if job != nil && job.HeadPod != "" {
				m.mode = viewLogs
				m.logPodName = job.HeadPod
				m.logPodNs = job.Namespace
				m.logHScroll = 0
				m.logViewport = newLogViewport(m.width, m.height)
				m.logViewport.SetContent("Loading logs...")
				return m, fetchLogsCmd(m.fetcher, job.Namespace, job.HeadPod)
			} else if job != nil {
				m.flashMsg = dimStyle.Render("No head pod available yet")
				m.flashTime = time.Now()
			}
		} else {
			pod := m.selectedPodInfo()
			if pod != nil {
				m.mode = viewLogs
				m.logPodName = pod.Name
				m.logPodNs = pod.Namespace
				m.logHScroll = 0
				m.logViewport = newLogViewport(m.width, m.height)
				m.logViewport.SetContent("Loading logs...")
				return m, fetchLogsCmd(m.fetcher, pod.Namespace, pod.Name)
			}
		}
		return m, nil

	case key.Matches(msg, keys.Exec):
		if m.tab == tabPods {
			pod := m.selectedPodInfo()
			if pod != nil {
				return m, execIntoCmd(pod.Namespace, pod.Name)
			}
		}
		return m, nil

	case key.Matches(msg, keys.Dashboard):
		if m.tab == tabJobs {
			job := m.selectedJobInfo()
			if job != nil && job.HeadPod != "" {
				m.pfLocalPort = 0
				m.mode = viewDashboard
				return m, startPortForwardCmd(job.Namespace, job.HeadPod)
			} else if job != nil && job.ClusterName != "" {
				// Head pod not found yet — try to find it
				m.pfLocalPort = 0
				m.mode = viewDashboard
				return m, startPortForwardByClusterCmd(m.fetcher, job.Namespace, job.ClusterName)
			} else if job != nil {
				m.flashMsg = dimStyle.Render("No cluster/head pod for this job yet")
				m.flashTime = time.Now()
			}
		}
		return m, nil

	case key.Matches(msg, keys.Namespace):
		m.mode = viewNSPicker
		m.nsCursor = 0
		return m, nil

	case key.Matches(msg, keys.AllNS):
		m.allNS = !m.allNS
		if m.allNS {
			m.namespace = ""
		}
		m.rebuildTables()
		return m, fetchDataCmd(m.fetcher, m.namespace)

	case key.Matches(msg, keys.Kill):
		if m.tab == tabJobs {
			job := m.selectedJobInfo()
			if job != nil {
				m.killName = job.Name
				m.killNS = job.Namespace
				m.mode = viewConfirmKill
				return m, nil
			}
		}
		return m, nil

	case key.Matches(msg, keys.KillPfx):
		if m.tab == tabJobs {
			job := m.selectedJobInfo()
			if job != nil {
				m.killPrefix = jobPrefix(job.Name)
				m.killNS = job.Namespace
				m.killCount = m.countJobsWithPrefix(m.killPrefix)
				m.mode = viewConfirmKillPrefix
				return m, nil
			}
		}
		return m, nil
	}

	// Forward to active table
	var cmd tea.Cmd
	if m.tab == tabJobs {
		m.jobTable, cmd = m.jobTable.Update(msg)
		if row := m.jobTable.SelectedRow(); row != nil {
			col := 0
			if m.allNS {
				col = 1
			}
			if len(row) > col {
				m.selectedJob = row[col]
			}
		}
	} else {
		m.podTable, cmd = m.podTable.Update(msg)
		if row := m.podTable.SelectedRow(); row != nil {
			col := 0
			if m.allNS {
				col = 1
			}
			if len(row) > col {
				m.selectedPod = row[col]
			}
		}
	}
	return m, cmd
}

func (m AppModel) handleJobPodsKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Escape):
		m.mode = viewJobs
		m.drillPods = nil
		m.rebuildTables()
		return m, nil
	case key.Matches(msg, keys.Quit):
		if m.pfCancel != nil {
			m.pfCancel()
		}
		return m, tea.Quit
	case key.Matches(msg, keys.Enter), key.Matches(msg, keys.Logs):
		pod := m.selectedDrillPodInfo()
		if pod != nil {
			m.mode = viewLogs
			m.logPodName = pod.Name
			m.logPodNs = pod.Namespace
			m.logViewport = newLogViewport(m.width, m.height)
			m.logViewport.SetContent("Loading logs...")
			return m, fetchLogsCmd(m.fetcher, pod.Namespace, pod.Name)
		}
	case key.Matches(msg, keys.Exec):
		pod := m.selectedDrillPodInfo()
		if pod != nil {
			return m, execIntoCmd(pod.Namespace, pod.Name)
		}
	}
	var cmd tea.Cmd
	m.podTable, cmd = m.podTable.Update(msg)
	return m, cmd
}

func (m AppModel) handleSearchKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEscape:
		m.searching = false
		m.filter = ""
		m.refreshTables()
		return m, nil
	case tea.KeyEnter:
		m.searching = false
		m.filter = m.searchInput.Value()
		m.refreshTables()
		return m, nil
	}
	var cmd tea.Cmd
	m.searchInput, cmd = m.searchInput.Update(msg)
	// Live filter as you type
	m.filter = m.searchInput.Value()
	m.refreshTables()
	return m, cmd
}

func (m AppModel) handleLogKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Escape):
		m.logHScroll = 0
		// Return to wherever we came from
		if m.drillCluster != "" {
			m.mode = viewJobPods
		} else if m.tab == tabPods {
			m.mode = viewPods
		} else {
			m.mode = viewJobs
		}
		return m, nil
	case key.Matches(msg, keys.Quit):
		return m, tea.Quit
	case key.Matches(msg, keys.Left):
		if m.logHScroll > 0 {
			m.logHScroll -= 8
			if m.logHScroll < 0 {
				m.logHScroll = 0
			}
		}
		return m, nil
	case key.Matches(msg, keys.Right):
		m.logHScroll += 8
		return m, nil
	}
	var cmd tea.Cmd
	m.logViewport, cmd = m.logViewport.Update(msg)
	return m, cmd
}

func (m AppModel) handleNSPickerKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	nsList := m.nsPickerList()
	switch {
	case key.Matches(msg, keys.Escape):
		m.mode = viewJobs
		if m.tab == tabPods {
			m.mode = viewPods
		}
		return m, nil
	case key.Matches(msg, keys.Up):
		if m.nsCursor > 0 {
			m.nsCursor--
		}
	case key.Matches(msg, keys.Down):
		if m.nsCursor < len(nsList)-1 {
			m.nsCursor++
		}
	case key.Matches(msg, keys.Enter):
		if m.nsCursor < len(nsList) {
			selected := nsList[m.nsCursor]
			if selected == "(all namespaces)" {
				m.namespace = ""
				m.allNS = true
			} else {
				m.namespace = selected
				m.allNS = false
			}
			m.mode = viewJobs
			if m.tab == tabPods {
				m.mode = viewPods
			}
			m.rebuildTables()
			return m, fetchDataCmd(m.fetcher, m.namespace)
		}
	}
	return m, nil
}

func (m AppModel) handleConfirmKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Yes):
		if m.mode == viewConfirmKill {
			m.mode = viewJobs
			return m, deleteRayJobCmd(m.fetcher, m.killNS, m.killName)
		}
		// prefix kill
		m.mode = viewJobs
		ns := m.killNS
		if m.allNS {
			ns = ""
		}
		return m, deleteRayJobsPrefixCmd(m.fetcher, ns, m.killPrefix)
	case key.Matches(msg, keys.No), key.Matches(msg, keys.Escape):
		m.mode = viewJobs
		return m, nil
	}
	return m, nil
}

func (m AppModel) handleDashboardKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Any key closes the dashboard dialog and stops port-forward
	if m.pfCancel != nil {
		m.pfCancel()
		m.pfCancel = nil
	}
	m.mode = viewJobs
	return m, nil
}

// Helpers

func (m AppModel) tableHeight() int {
	h := m.height - 12 // tabs + gpu panel + status bar
	if m.searching {
		h--
	}
	if h < 5 {
		h = 5
	}
	return h
}

func (m *AppModel) refreshTables() {
	// Save current cursor positions
	jobCursor := m.jobTable.Cursor()
	podCursor := m.podTable.Cursor()

	// Update job table rows (keep the table widget, just swap rows)
	m.jobTable.SetRows(jobRows(m.data.RayJobs, m.allNS, m.filter, m.sortCol, m.sortAsc))
	m.jobTable.SetCursor(jobCursor)

	// Update pod table rows
	if m.mode == viewJobPods && m.drillPods != nil {
		m.podTable.SetRows(podRows(m.drillPods, false, m.filter))
	} else {
		m.podTable.SetRows(podRows(m.data.Pods, m.allNS, m.filter))
	}
	m.podTable.SetCursor(podCursor)
}

// rebuildTables recreates table widgets (call on resize or NS toggle, not on data refresh).
func (m *AppModel) rebuildTables() {
	th := m.tableHeight()
	jobCursor := m.jobTable.Cursor()
	podCursor := m.podTable.Cursor()

	m.jobTable = newJobTable(m.width, th, m.allNS)
	m.jobTable.SetRows(jobRows(m.data.RayJobs, m.allNS, m.filter, m.sortCol, m.sortAsc))
	m.jobTable.SetCursor(jobCursor)

	if m.mode == viewJobPods && m.drillPods != nil {
		m.podTable = newPodTable(m.width, th, false)
		m.podTable.SetRows(podRows(m.drillPods, false, m.filter))
	} else {
		m.podTable = newPodTable(m.width, th, m.allNS)
		m.podTable.SetRows(podRows(m.data.Pods, m.allNS, m.filter))
	}
	m.podTable.SetCursor(podCursor)
}

func (m AppModel) selectedJobInfo() *model.RayJobInfo {
	row := m.jobTable.SelectedRow()
	if row == nil {
		return nil
	}
	nameCol := 0
	if m.allNS {
		nameCol = 1
	}
	if len(row) <= nameCol {
		return nil
	}
	name := row[nameCol]
	for i := range m.data.RayJobs {
		if m.data.RayJobs[i].Name == name {
			return &m.data.RayJobs[i]
		}
	}
	return nil
}

func (m AppModel) selectedPodInfo() *model.PodInfo {
	row := m.podTable.SelectedRow()
	if row == nil {
		return nil
	}
	nameCol := 0
	if m.allNS {
		nameCol = 1
	}
	if len(row) <= nameCol {
		return nil
	}
	name := row[nameCol]
	for i := range m.data.Pods {
		if m.data.Pods[i].Name == name {
			return &m.data.Pods[i]
		}
	}
	return nil
}

func (m AppModel) selectedDrillPodInfo() *model.PodInfo {
	row := m.podTable.SelectedRow()
	if row == nil || len(row) == 0 {
		return nil
	}
	name := row[0] // drill-down doesn't show NS column
	for i := range m.drillPods {
		if m.drillPods[i].Name == name {
			return &m.drillPods[i]
		}
	}
	return nil
}

func (m AppModel) countJobsWithPrefix(prefix string) int {
	count := 0
	for _, j := range m.data.RayJobs {
		if strings.HasPrefix(j.Name, prefix) {
			count++
		}
	}
	return count
}

func (m AppModel) nsPickerList() []string {
	list := []string{"(all namespaces)"}
	list = append(list, m.data.Namespaces...)
	return list
}

// Render helpers

func (m AppModel) renderNSPickerView() string {
	nsList := m.nsPickerList()
	var b strings.Builder
	b.WriteString(titleStyle.Render("Select Namespace") + "\n\n")
	for i, ns := range nsList {
		if i == m.nsCursor {
			b.WriteString(nsSelectedStyle.Render("  > " + ns) + "\n")
		} else {
			b.WriteString("    " + ns + "\n")
		}
	}
	b.WriteString("\n" + dimStyle.Render("  enter: select  esc: cancel"))

	pickerWidth := 40
	if pickerWidth > m.width-4 {
		pickerWidth = m.width - 4
	}
	picker := nsPickerStyle.Width(pickerWidth).Render(b.String())

	pickerLines := strings.Count(picker, "\n") + 1
	topPad := (m.height - pickerLines) / 2
	if topPad < 0 {
		topPad = 0
	}
	return strings.Repeat("\n", topPad) + picker
}

func (m AppModel) renderKillConfirm() string {
	msg := fmt.Sprintf("Delete RayJob %s?", redStyle.Render(m.killName))
	if m.killNS != "" {
		msg += fmt.Sprintf("\nNamespace: %s", m.killNS)
	}
	msg += "\n\nThis will terminate the job and all its pods."
	msg += "\n\n" + dimStyle.Render("y: confirm  n/esc: cancel")
	return confirmDialogStyle.Render(msg)
}

func (m AppModel) renderKillPrefixConfirm() string {
	msg := fmt.Sprintf("Delete all %s RayJobs matching %s?",
		redStyle.Render(fmt.Sprintf("%d", m.killCount)),
		redStyle.Render(m.killPrefix+"*"),
	)
	if m.killNS != "" && !m.allNS {
		msg += fmt.Sprintf("\nNamespace: %s", m.killNS)
	} else {
		msg += "\nScope: all namespaces"
	}
	msg += "\n\nThis will terminate all matching jobs and their pods."
	msg += "\n\n" + dimStyle.Render("y: confirm  n/esc: cancel")
	return confirmDialogStyle.Render(msg)
}

func (m AppModel) renderDashboardDialog() string {
	if m.pfLocalPort == 0 {
		msg := cyanStyle.Render("Ray Dashboard") + "\n\n"
		msg += "Starting port-forward..."
		return dashboardStyle.Render(msg)
	}
	url := fmt.Sprintf("http://localhost:%d", m.pfLocalPort)
	msg := cyanStyle.Render("Ray Dashboard") + "\n\n"
	msg += greenStyle.Render("Port-forward active") + "\n"
	msg += fmt.Sprintf("  %s\n", url)
	msg += "\nOpened in browser."
	msg += "\n\n" + dimStyle.Render("Press any key to stop port-forward and close")
	return dashboardStyle.Render(msg)
}

func (m AppModel) renderStatusBar() string {
	ns := m.namespace
	if m.allNS {
		ns = "all namespaces"
	}

	var help string
	if m.tab == tabJobs {
		help = "q:quit tab:pods /:search s:sort x:kill X:kill-pfx d:dashboard l:logs enter:drill"
	} else {
		help = "q:quit tab:jobs /:search n:ns e:exec enter:logs"
	}

	parts := []string{
		fmt.Sprintf("ns:%s", ns),
		help,
	}
	status := " " + strings.Join(parts, "  │  ")

	if m.flashMsg != "" {
		status += "  │  " + m.flashMsg
	}
	if m.err != nil {
		status += "  │  " + errorStyle.Render(fmt.Sprintf("err: %v", m.err))
	}
	return statusBarStyle.Width(m.width).Render(status)
}

// hScrollView applies horizontal scrolling to a multi-line rendered string.
func hScrollView(view string, offset, width int) string {
	lines := strings.Split(view, "\n")
	for i, line := range lines {
		lines[i] = ansi.Cut(line, offset, offset+width)
	}
	return strings.Join(lines, "\n")
}

// jobPrefix extracts the common prefix from a RayJob name.
func jobPrefix(name string) string {
	parts := strings.Split(name, "-")
	if len(parts) <= 1 {
		return name
	}
	// Strip the last segment (random suffix)
	return strings.Join(parts[:len(parts)-1], "-") + "-"
}

// Commands

func fetchDataCmd(client *k8s.Client, namespace string) tea.Cmd {
	return func() tea.Msg {
		data, err := client.FetchAll(context.Background(), namespace)
		return dataMsg{data: data, err: err}
	}
}

func fetchLogsCmd(client *k8s.Client, namespace, podName string) tea.Cmd {
	return func() tea.Msg {
		content, err := client.GetPodLogs(context.Background(), namespace, podName)
		return logMsg{podName: podName, content: content, err: err}
	}
}

type jobPodsMsg struct {
	pods []model.PodInfo
	err  error
}

func fetchJobPodsCmd(client *k8s.Client, namespace, clusterName, jobName string) tea.Cmd {
	return func() tea.Msg {
		pods, err := client.FetchPodsForRayJob(context.Background(), namespace, clusterName, jobName)
		return jobPodsMsg{pods: pods, err: err}
	}
}

type portForwardMsg struct {
	localPort int
	cancel    context.CancelFunc
	err       error
}

func doPortForward(namespace, headPod string) tea.Msg {
	// Find a free port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return portForwardMsg{err: fmt.Errorf("find free port: %w", err)}
	}
	localPort := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	// Start kubectl port-forward as a subprocess
	pfCtx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(pfCtx, "kubectl", "port-forward",
		fmt.Sprintf("pod/%s", headPod),
		fmt.Sprintf("%d:8265", localPort),
		"-n", namespace,
	)
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		cancel()
		return portForwardMsg{err: fmt.Errorf("kubectl port-forward: %w", err)}
	}

	// Wait in background so process gets cleaned up
	go cmd.Wait()

	// Give it a moment to establish the tunnel
	time.Sleep(800 * time.Millisecond)

	// Open browser
	_ = exec.Command("open", fmt.Sprintf("http://localhost:%d", localPort)).Start()

	return portForwardMsg{localPort: localPort, cancel: cancel}
}

func startPortForwardCmd(namespace, headPod string) tea.Cmd {
	return func() tea.Msg {
		return doPortForward(namespace, headPod)
	}
}

func startPortForwardByClusterCmd(client *k8s.Client, namespace, clusterName string) tea.Cmd {
	return func() tea.Msg {
		headPod, err := client.FindHeadPod(context.Background(), namespace, clusterName)
		if err != nil {
			return portForwardMsg{err: err}
		}
		return doPortForward(namespace, headPod)
	}
}

func deleteRayJobCmd(client *k8s.Client, namespace, name string) tea.Cmd {
	return func() tea.Msg {
		err := client.DeleteRayJob(context.Background(), namespace, name)
		if err != nil {
			return deleteResultMsg{err: err}
		}
		return deleteResultMsg{deleted: []string{name}}
	}
}

func deleteRayJobsPrefixCmd(client *k8s.Client, namespace, prefix string) tea.Cmd {
	return func() tea.Msg {
		deleted, err := client.DeleteRayJobsWithPrefix(context.Background(), namespace, prefix)
		return deleteResultMsg{deleted: deleted, err: err}
	}
}

type execDoneMsg struct{ err error }

func execIntoCmd(namespace, podName string) tea.Cmd {
	c := exec.Command("kubectl", "exec", "-it",
		"-n", namespace,
		podName,
		"--", "sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi",
	)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		return execDoneMsg{err: err}
	})
}

func logTickCmd() tea.Cmd {
	return tea.Tick(1*time.Second, func(t time.Time) tea.Msg {
		return logTickMsg(t)
	})
}

func fetchLogsSinceCmd(client *k8s.Client, namespace, podName string, since time.Time) tea.Cmd {
	return func() tea.Msg {
		content, err := client.GetPodLogsSince(context.Background(), namespace, podName, since)
		return logRefreshMsg{content: content, err: err}
	}
}

func tickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}
