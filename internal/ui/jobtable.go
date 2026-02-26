package ui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/waleko/ktop/internal/model"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/lipgloss"
)

func newJobTable(width, height int, showNS bool) table.Model {
	cols := jobColumns(width, showNS)
	t := table.New(
		table.WithColumns(cols),
		table.WithFocused(true),
		table.WithHeight(height),
	)
	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240")).
		BorderBottom(true).
		Bold(true)
	s.Selected = s.Selected.
		Foreground(lipgloss.Color("229")).
		Background(lipgloss.Color("57")).
		Bold(false)
	t.SetStyles(s)
	return t
}

func jobColumns(width int, showNS bool) []table.Column {
	if showNS {
		nsW := 14
		statusW := 12
		workersW := 9
		gpuW := 5
		durW := 10
		ageW := 8
		fixed := nsW + statusW + workersW + gpuW + durW + ageW + 10
		nameW := max(20, width-fixed)
		return []table.Column{
			{Title: "NAMESPACE", Width: nsW},
			{Title: "NAME", Width: nameW},
			{Title: "STATUS", Width: statusW},
			{Title: "WORKERS", Width: workersW},
			{Title: "GPU", Width: gpuW},
			{Title: "DURATION", Width: durW},
			{Title: "AGE", Width: ageW},
		}
	}
	statusW := 12
	workersW := 9
	gpuW := 5
	durW := 10
	ageW := 8
	fixed := statusW + workersW + gpuW + durW + ageW + 8
	nameW := max(20, width-fixed)
	return []table.Column{
		{Title: "NAME", Width: nameW},
		{Title: "STATUS", Width: statusW},
		{Title: "WORKERS", Width: workersW},
		{Title: "GPU", Width: gpuW},
		{Title: "DURATION", Width: durW},
		{Title: "AGE", Width: ageW},
	}
}

func jobRows(jobs []model.RayJobInfo, showNS bool, filter string, sortCol int, sortAsc bool) []table.Row {
	filtered := filterJobs(jobs, filter)
	sortJobs(filtered, sortCol, sortAsc)

	rows := make([]table.Row, 0, len(filtered))
	for _, j := range filtered {
		status := j.DisplayStatus()
		workers := fmt.Sprintf("%d/%d", j.WorkersReady, j.WorkersDesired)
		gpu := ""
		if j.GPURequest > 0 {
			gpu = fmt.Sprintf("%d", j.GPURequest)
		}
		dur := formatDuration(j.Duration)
		age := formatAge(j.Age)

		if showNS {
			rows = append(rows, table.Row{j.Namespace, j.Name, status, workers, gpu, dur, age})
		} else {
			rows = append(rows, table.Row{j.Name, status, workers, gpu, dur, age})
		}
	}
	return rows
}

func filterJobs(jobs []model.RayJobInfo, filter string) []model.RayJobInfo {
	if filter == "" {
		return jobs
	}
	lower := strings.ToLower(filter)
	var result []model.RayJobInfo
	for _, j := range jobs {
		if strings.Contains(strings.ToLower(j.Name), lower) {
			result = append(result, j)
		}
	}
	return result
}

func sortJobs(jobs []model.RayJobInfo, col int, asc bool) {
	sort.SliceStable(jobs, func(i, j int) bool {
		var less bool
		switch col {
		case 0: // Name
			less = jobs[i].Name < jobs[j].Name
		case 1: // Status
			less = jobs[i].DisplayStatus() < jobs[j].DisplayStatus()
		case 2: // GPU
			less = jobs[i].GPURequest < jobs[j].GPURequest
		case 3: // Duration
			less = jobs[i].Duration < jobs[j].Duration
		case 4: // Age
			less = jobs[i].Age < jobs[j].Age
		default:
			less = jobs[i].Name < jobs[j].Name
		}
		if !asc {
			return !less
		}
		return less
	})
}

var sortColumnNames = []string{"Name", "Status", "GPU", "Duration", "Age"}

func formatDuration(d time.Duration) string {
	if d <= 0 {
		return "-"
	}
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		m := int(d.Minutes())
		s := int(d.Seconds()) % 60
		return fmt.Sprintf("%dm%ds", m, s)
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	return fmt.Sprintf("%dh%dm", h, m)
}
