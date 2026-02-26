package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/waleko/ktop/internal/model"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/lipgloss"
)

func newPodTable(width, height int, showNS bool) table.Model {
	cols := podColumns(width, showNS)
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

func podColumns(width int, showNS bool) []table.Column {
	if showNS {
		nsW := 14
		statusW := 18
		ageW := 8
		nodeW := 20
		gpuW := 5
		restartW := 9
		typeW := 8
		fixed := nsW + statusW + ageW + nodeW + gpuW + restartW + typeW + 14
		nameW := max(20, width-fixed)
		return []table.Column{
			{Title: "NAMESPACE", Width: nsW},
			{Title: "NAME", Width: nameW},
			{Title: "TYPE", Width: typeW},
			{Title: "STATUS", Width: statusW},
			{Title: "AGE", Width: ageW},
			{Title: "NODE", Width: nodeW},
			{Title: "GPU", Width: gpuW},
			{Title: "RESTARTS", Width: restartW},
		}
	}
	statusW := 18
	ageW := 8
	nodeW := 20
	gpuW := 5
	restartW := 9
	typeW := 8
	fixed := statusW + ageW + nodeW + gpuW + restartW + typeW + 10
	nameW := max(20, width-fixed)
	return []table.Column{
		{Title: "NAME", Width: nameW},
		{Title: "TYPE", Width: typeW},
		{Title: "STATUS", Width: statusW},
		{Title: "AGE", Width: ageW},
		{Title: "NODE", Width: nodeW},
		{Title: "GPU", Width: gpuW},
		{Title: "RESTARTS", Width: restartW},
	}
}

func podRows(pods []model.PodInfo, showNS bool, filter string) []table.Row {
	rows := make([]table.Row, 0, len(pods))
	lower := strings.ToLower(filter)
	for _, p := range pods {
		if filter != "" && !strings.Contains(strings.ToLower(p.Name), lower) {
			continue
		}
		gpu := ""
		if p.GPURequest > 0 {
			gpu = fmt.Sprintf("%d", p.GPURequest)
		}
		age := formatAge(p.Age)
		restarts := fmt.Sprintf("%d", p.Restarts)
		nodeType := p.NodeType
		if nodeType == "" {
			nodeType = "-"
		}

		if showNS {
			rows = append(rows, table.Row{p.Namespace, p.Name, nodeType, p.Status, age, p.Node, gpu, restarts})
		} else {
			rows = append(rows, table.Row{p.Name, nodeType, p.Status, age, p.Node, gpu, restarts})
		}
	}
	return rows
}

func formatAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
