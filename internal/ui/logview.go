package ui

import (
	"fmt"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
)

func newLogViewport(width, height int) viewport.Model {
	// Use a very wide width so lines aren't wrapped/truncated by the viewport.
	// Horizontal clipping is done separately via hScrollView.
	vp := viewport.New(10000, height-2)
	return vp
}

func renderLogHeader(podName string, following bool, hScroll int) string {
	title := fmt.Sprintf(" Logs: %s ", podName)
	var indicator string
	if following {
		indicator = greenStyle.Render(" [following] ")
	} else {
		indicator = dimStyle.Render(" [paused] ")
	}
	scroll := ""
	if hScroll > 0 {
		scroll = dimStyle.Render(fmt.Sprintf(" [→%d] ", hScroll))
	}
	help := dimStyle.Render(" esc:back  j/k:scroll  ←→:pan  G:bottom ")
	return lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("229")).
		Background(lipgloss.Color("57")).
		Render(title) + indicator + scroll + help
}
