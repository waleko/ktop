package ui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/waleko/ktop/internal/model"
	"github.com/charmbracelet/lipgloss"
)

func renderGPUPanel(data model.ClusterData, width int) string {
	panelWidth := width - 4

	// Pending pods warning (always cluster-wide)
	pendingLine := renderPendingWarning(data.Pending)

	if len(data.NodeGPUs) == 0 {
		content := dimStyle.Render("  GPU Resources: no GPU nodes detected")
		if pendingLine != "" {
			content = pendingLine + "\n" + content
		}
		return gpuPanelStyle.Width(panelWidth).Render(content)
	}

	g := data.GPUCluster
	pct := float64(0)
	if g.TotalGPUs > 0 {
		pct = float64(g.AllocatedGPUs) / float64(g.TotalGPUs) * 100
	}

	// Title with GPU model if detected
	title := "GPU Resources"
	if data.GPUModel != "" {
		title = fmt.Sprintf("GPU Resources (%s)", data.GPUModel)
	}
	header := titleStyle.Render(title)

	summary := fmt.Sprintf("  Total: %d  │  Allocated: %d  │  Free: %d", g.TotalGPUs, g.AllocatedGPUs, g.FreeGPUs)
	bar := renderBar(pct, width-8)

	// Per-node sparkline
	sparkline := renderNodeSparkline(data.NodeGPUs)

	// Per-namespace breakdown
	var nsParts []string
	namespaces := sortedNSKeys(data.GPUByNS)
	for _, ns := range namespaces {
		s := data.GPUByNS[ns]
		if s.AllocatedGPUs > 0 {
			nsParts = append(nsParts, fmt.Sprintf("%s: %d", ns, s.AllocatedGPUs))
		}
	}
	nsLine := ""
	if len(nsParts) > 0 {
		nsLine = "\n  " + dimStyle.Render("By namespace: ") + strings.Join(nsParts, "  │  ")
	}

	content := header + "\n" + summary + "\n  " + bar + "  " + sparkline + nsLine
	if pendingLine != "" {
		content = pendingLine + "\n" + content
	}
	return gpuPanelStyle.Width(panelWidth).Render(content)
}

// renderPendingWarning shows a cluster-wide pending pods alert.
func renderPendingWarning(p model.PendingInfo) string {
	if p.TotalPending == 0 {
		return ""
	}

	var msg string
	if p.PendingWithGPU > 0 {
		msg = fmt.Sprintf("  %s %d pending pods cluster-wide (%d waiting for GPU)",
			redStyle.Render("⚠"),
			p.TotalPending,
			p.PendingWithGPU,
		)
	} else {
		msg = fmt.Sprintf("  %s %d pending pods cluster-wide",
			yellowStyle.Render("⚠"),
			p.TotalPending,
		)
	}

	// Per-namespace breakdown of pending
	var parts []string
	namespaces := sortedNSKeysInt(p.PendingByNS)
	for _, ns := range namespaces {
		count := p.PendingByNS[ns]
		parts = append(parts, fmt.Sprintf("%s:%d", ns, count))
	}
	if len(parts) > 0 {
		msg += "  " + dimStyle.Render("[") + strings.Join(parts, " ") + dimStyle.Render("]")
	}

	return msg
}

func sortedNSKeysInt(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func renderBar(pct float64, maxWidth int) string {
	if maxWidth < 10 {
		maxWidth = 10
	}
	barWidth := maxWidth - 20 // room for percentage + sparkline
	if barWidth < 5 {
		barWidth = 5
	}

	filled := int(float64(barWidth) * pct / 100)
	if filled > barWidth {
		filled = barWidth
	}

	var barColor lipgloss.Style
	switch {
	case pct >= 90:
		barColor = redStyle
	case pct >= 70:
		barColor = yellowStyle
	default:
		barColor = greenStyle
	}

	bar := barColor.Render(strings.Repeat("█", filled)) + dimStyle.Render(strings.Repeat("░", barWidth-filled))
	return fmt.Sprintf("%s %5.1f%%", bar, pct)
}

// renderNodeSparkline shows per-node GPU utilization as block characters.
func renderNodeSparkline(nodes []model.NodeGPUDetail) string {
	if len(nodes) == 0 {
		return ""
	}

	var chars []string
	for _, n := range nodes {
		if n.Allocatable == 0 {
			chars = append(chars, dimStyle.Render("░"))
			continue
		}
		pct := float64(n.Used) / float64(n.Allocatable) * 100
		var ch string
		switch {
		case pct <= 0:
			ch = dimStyle.Render("░")
		case pct <= 50:
			ch = greenStyle.Render("▒")
		case pct < 100:
			ch = yellowStyle.Render("▓")
		default:
			ch = redStyle.Render("█")
		}
		chars = append(chars, ch)
	}
	return dimStyle.Render("nodes[") + strings.Join(chars, "") + dimStyle.Render("]")
}

func sortedNSKeys(m map[string]model.GPUSummary) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
