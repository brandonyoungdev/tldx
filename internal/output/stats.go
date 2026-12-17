package output

import (
	"fmt"

	"charm.land/lipgloss/v2"
)

type Stats struct {
	Total        int
	Available    int
	NotAvailable int
	ForSale      int
	TimedOut     int
	Errored      int
	Reserved     int
	Uncheckable  int
	Unchecked    int
}

var Stat = Stats{}

// RenderStatsSummary renders the stats box in color.
func RenderStatsSummary() string {
	return renderStatsSummary(false)
}

// StatsSummary renders the stats box, without color or bold when the
// service is in no-color mode.
func (s *StyleService) StatsSummary() string {
	return renderStatsSummary(s.IsNoColor())
}

func renderStatsSummary(noColor bool) string {
	baseStyle := lipgloss.NewStyle()
	if !noColor {
		baseStyle = baseStyle.Bold(true)
	}

	// Widths for number and label padding
	numberWidth := 2
	labelWidth := 14

	// Color helper
	color := func(c string) lipgloss.Style {
		if noColor {
			return baseStyle
		}
		return baseStyle.Foreground(lipgloss.Color(c))
	}

	type statRow struct {
		emoji string
		count int
		label string
		color string
	}

	stats := []statRow{
		{"🔍", Stat.Total, "searched", "14"},      // Bright Blue
		{"✅", Stat.Available, "available", "10"}, // Bright Green
		{"❌", Stat.NotAvailable, "taken", "9"},   // Red
		{"⏳", Stat.TimedOut, "timed out", "12"},  // Intense Yellow
		{"🟡", Stat.Errored, "errored", "3"},      // Yellow
	}

	if Stat.Reserved > 0 {
		stats = append(stats, statRow{"🔒", Stat.Reserved, "reserved", "8"}) // Gray
	}
	if Stat.Uncheckable > 0 {
		stats = append(stats, statRow{"🟡", Stat.Uncheckable, "not checkable", "3"}) // Yellow
	}
	if Stat.Unchecked > 0 {
		stats = append(stats, statRow{"➖", Stat.Unchecked, "not for sale", "8"}) // Gray
	}
	if Stat.ForSale > 0 {
		stats = append(stats, statRow{"💰", Stat.ForSale, "for sale", "13"}) // Magenta
	}

	var blocks []string
	for _, stat := range stats {
		// emoji + space + padded number + space + padded label
		formatted := fmt.Sprintf(
			"%s%*d %-*s",
			stat.emoji,
			numberWidth,
			stat.count,
			labelWidth,
			stat.label,
		)
		blocks = append(blocks, color(stat.color).Render(formatted))
	}

	content := lipgloss.JoinHorizontal(lipgloss.Top, blocks...)

	// Wrap in border
	border := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		Padding(0, 1).
		MarginTop(1).
		MarginBottom(1).
		Align(lipgloss.Left)
	if !noColor {
		border = border.BorderForeground(lipgloss.Color("14"))
	}

	return border.Render(content)
}
