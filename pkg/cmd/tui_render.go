/*
Copyright 2025 David Arnold
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package cmd

import (
	"context"
	"fmt"
	"strings"

	ui "github.com/gizak/termui/v3"
	"github.com/gizak/termui/v3/widgets"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	"k8s.io/client-go/kubernetes"
)

const (
	// Progress bar thresholds
	thresholdLow    = 50.0
	thresholdMedium = 75.0
	thresholdHigh   = 90.0
)

// menuText is the key reference under the table.
const menuText = " Views: [o]Nodes [n]Namespaces [p]Pods [d]Deployments [G]GPUs | " +
	"Toggle: [e]Efficiency [b]Bars [%]Percent [r]Raw [u]GPU [w]Cloud [v]Version [a]Age [g]Group\n" +
	" Sort: [1]Status [2]Name [3]CPU [4]Memory | [?]Settings [q]Quit"

// redraw fetches the current view and draws the whole screen. It and
// drawSettings are the only functions that draw; the rest of the TUI changes
// state and builds widgets, which tests can check without a terminal.
func redraw(ctx context.Context, k8sClient kubernetes.Interface, state *TUIState) error {
	state.termWidth, state.termHeight = ui.TerminalDimensions()

	header, data, metrics, err := fetchViewData(ctx, k8sClient, state)
	// Forget memoized resources of pods that are gone.
	core.SweepPodResourceCache()
	if err != nil {
		return err
	}
	ui.Render(buildFrame(state, header, data, metrics)...)
	return nil
}

// drawSettings draws only the settings panel over the screen, without
// fetching, so that the panel responds at once.
func drawSettings(state *TUIState) {
	state.termWidth, state.termHeight = ui.TerminalDimensions()
	ui.Render(settingsOverlay(state)...)
}

// buildFrame lays out the screen for a view's header, rows and per-row
// metrics at the size in state, in drawing order: the summary bar (unless
// compact), the table, the key menu, the status bar, and the settings panel
// when it is open. Each frame gets new widgets, so no row color or setting
// carries over from the previous one.
func buildFrame(state *TUIState, header []string, data [][]string, metrics []ResourceMetrics) []ui.Drawable {
	termWidth, termHeight := state.termWidth, state.termHeight

	// Add progress bars to data if enabled
	if state.showBars && len(metrics) > 0 {
		// Calculate base column count (number of non-resource columns to skip)
		baseColCount := 1 // Default for namespace/pod/deployment views (just name column)

		if state.mode == ViewNodes {
			// NODE, STATUS are the base columns
			baseColCount = 2
			// Add optional columns that come before resource columns
			if state.showNodeVersion {
				baseColCount++
			}
			if state.showNodeAge {
				baseColCount++
			}
			if state.showNodeGroup {
				baseColCount++
			}
		}
		// GPU column comes after resource columns but before cloud, so we
		// don't add it to baseColCount (it IS a resource column).
		data = addProgressBars(data, metrics, state.showPercentages, baseColCount, state.mode)
	}

	// Calculate summary stats
	summaryStats := calculateSummaryStats(metrics)

	// Calculate table height based on compact mode (leave room for summary and shortcuts)
	summaryHeight := 3
	shortcutsHeight := 2                                            // Changed from 1 to 2 for two-line menu
	tableHeight := termHeight - 4 - summaryHeight - shortcutsHeight // 4 = status bar (1) + borders (3)
	if state.compactMode {
		tableHeight = termHeight - 4 - shortcutsHeight
		summaryHeight = 0
	}

	var frame []ui.Drawable
	// Summary bar at the top (if not compact)
	if !state.compactMode {
		frame = append(frame, summaryBar(summaryStats, termWidth, state))
	}

	table := widgets.NewTable()
	table.Rows = append([][]string{header}, data...)
	if state.efficiencyActive() {
		table.ColumnWidths = efficiencyColumnWidths(termWidth-2, len(header))
	}
	table.TextStyle = ui.NewStyle(ui.ColorWhite)
	table.RowSeparator = false
	table.BorderStyle = ui.NewStyle(ui.ColorCyan)
	table.SetRect(0, summaryHeight, termWidth, tableHeight+summaryHeight)
	table.RowStyles[0] = ui.NewStyle(ui.ColorWhite, ui.ColorBlack, ui.ModifierBold)

	// Color rows by utilization (not for deployments, GPUs and efficiency,
	// which have no usage per row)
	if state.mode != ViewDeployments && state.mode != ViewGPUs && !state.efficiencyActive() {
		applyRowColors(table, metrics, state.showBars)
	}

	// Highlight selected namespace row if in namespace view
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		rowMultiplier := getRowMultiplier(state.showBars && !state.efficiencyActive())
		selectedRow := (state.selectedNamespaceIndex * rowMultiplier) + 1 // +1 for header
		if selectedRow < len(table.Rows) {
			table.RowStyles[selectedRow] = ui.NewStyle(ui.ColorBlack, ui.ColorCyan, ui.ModifierBold)
		}
	}

	// The two-line key menu under the table. termui keeps a border's width
	// clear around a paragraph's text even when it has no border, so give
	// the rows above and below back to the text; otherwise only the first
	// line would show.
	menuBar := widgets.NewParagraph()
	menuBar.Border = false
	menuBar.PaddingTop, menuBar.PaddingBottom = -1, -1
	menuBar.Text = menuText
	menuBar.TextStyle = ui.NewStyle(ui.ColorYellow)
	menuBar.SetRect(0, tableHeight+summaryHeight, termWidth, tableHeight+summaryHeight+shortcutsHeight)

	statusBar := widgets.NewParagraph()
	statusBar.Text = statusLine(state)
	statusBar.Border = false
	statusBar.SetRect(0, tableHeight+summaryHeight+2, termWidth, tableHeight+summaryHeight+3)

	frame = append(frame, table, menuBar, statusBar)
	// Settings panel overlay if open
	return append(frame, settingsOverlay(state)...)
}

// statusLine is the status bar's text: the view, the time of the last
// refresh, how many nodes or pods are shown, active filters, the sort mode,
// and unsaved settings.
func statusLine(state *TUIState) string {
	modeStr := getModeString(state.mode)
	if state.efficiencyActive() {
		modeStr += " (EFFICIENCY)"
	}
	viewingInfo := ""
	switch state.mode {
	case ViewNodes:
		viewingInfo = fmt.Sprintf(" | Viewing Nodes: %d/%d", min(state.nodeLimit, state.totalNodes), state.totalNodes)
	case ViewPods:
		viewingInfo = fmt.Sprintf(" | Viewing Pods: %d/%d", min(state.podLimit, state.totalPods), state.totalPods)
	}

	// Add filter info if active
	filterInfo := ""
	if state.filterNodeGroup != "" {
		filterInfo = fmt.Sprintf(" | Filters: NodeGroup=%s", state.filterNodeGroup)
	}
	if state.filterCapacityType != "" {
		if filterInfo == "" {
			filterInfo = " | Filters: "
		} else {
			filterInfo += ", "
		}
		filterInfo += fmt.Sprintf("Capacity=%s", state.filterCapacityType)
	}

	// Add dirty indicator if modal is open
	dirtyIndicator := ""
	if state.modalDirty {
		dirtyIndicator = " | [⚠ Unsaved Changes](fg:yellow)"
	}

	sortInfo := fmt.Sprintf(" | Sort: %s ([1]status [2]name [3]cpu [4]memory)", getSortModeString(state.sortMode))

	return fmt.Sprintf(" %s | Updated: %s%s%s%s%s | [?]Settings [q]Quit",
		modeStr,
		state.lastUpdate.Format("15:04:05"),
		viewingInfo,
		filterInfo,
		sortInfo,
		dirtyIndicator)
}

// SummaryStats holds aggregate statistics for the summary bar.
type SummaryStats struct {
	TotalItems    int
	AvgCPUUsage   float64
	AvgMemUsage   float64
	MaxCPUUsage   float64
	MaxMemUsage   float64
	CriticalCount int
	WarningCount  int
	HealthyCount  int
}

// calculateSummaryStats computes aggregate statistics from the rows in metrics
// whose usage is known.
func calculateSummaryStats(metrics []ResourceMetrics) SummaryStats {
	var stats SummaryStats
	var totalCPU, totalMem float64
	for _, m := range metrics {
		if m.NoUsage {
			continue
		}
		stats.TotalItems++
		cpuPct := safePercentage(m.CPUUsage, m.CPUCapacity)
		memPct := safePercentage(m.MemUsage, m.MemCapacity)

		totalCPU += cpuPct
		totalMem += memPct

		if cpuPct > stats.MaxCPUUsage {
			stats.MaxCPUUsage = cpuPct
		}
		if memPct > stats.MaxMemUsage {
			stats.MaxMemUsage = memPct
		}

		maxPct := cpuPct
		if memPct > maxPct {
			maxPct = memPct
		}

		switch {
		case maxPct >= thresholdHigh:
			stats.CriticalCount++
		case maxPct >= thresholdMedium:
			stats.WarningCount++
		default:
			stats.HealthyCount++
		}
	}

	if stats.TotalItems == 0 {
		return stats
	}
	stats.AvgCPUUsage = totalCPU / float64(stats.TotalItems)
	stats.AvgMemUsage = totalMem / float64(stats.TotalItems)

	return stats
}

// summaryBar builds the summary bar at the top of the screen.
func summaryBar(stats SummaryStats, width int, state *TUIState) *widgets.Paragraph {
	mode, selectedNamespace := state.mode, state.selectedNamespace
	nodeLimit, podLimit := state.nodeLimit, state.podLimit
	totalNodes, totalPods := state.totalNodes, state.totalPods
	contextName, cloudProvider, cloudCluster := state.contextName, state.cloudProvider, state.cloudCluster

	summary := widgets.NewParagraph()
	summary.Border = true
	summary.BorderStyle = ui.NewStyle(ui.ColorCyan)
	summary.Title = " 🔍 Cluster Summary "
	summary.TitleStyle = ui.NewStyle(ui.ColorCyan, ui.ColorBlack, ui.ModifierBold)

	// Build summary text with status indicators
	healthIcon := fmt.Sprintf("[%s %d](fg:green)", statusReady, stats.HealthyCount)
	warnIcon := fmt.Sprintf("[%s %d](fg:yellow)", statusPending, stats.WarningCount)
	critIcon := fmt.Sprintf("[%s %d](fg:red)", statusNotReady, stats.CriticalCount)

	cpuBar := makeColoredBar(stats.AvgCPUUsage, 15)
	memBar := makeColoredBar(stats.AvgMemUsage, 15)

	// Add namespace display for scoped views
	namespaceInfo := ""
	if mode == ViewPods || mode == ViewDeployments {
		nsDisplay := "All Namespaces"
		if selectedNamespace != "" {
			nsDisplay = selectedNamespace
		}
		namespaceInfo = fmt.Sprintf(" │ [Namespace: [←→]](fg:cyan,mod:bold) [%s](fg:white,mod:bold)", nsDisplay)
	}

	// Add viewing display for nodes and pods
	viewingInfo := ""
	if mode == ViewNodes && totalNodes > 0 {
		viewingInfo = fmt.Sprintf(
			" │ [Viewing Nodes:](fg:cyan,mod:bold) [%d/%d](fg:white)",
			min(nodeLimit, totalNodes), totalNodes)
	} else if mode == ViewPods && totalPods > 0 {
		viewingInfo = fmt.Sprintf(
			" │ [Viewing Pods:](fg:cyan,mod:bold) [%d/%d](fg:white)",
			min(podLimit, totalPods), totalPods)
	}

	// Add large-cluster hint when we are only showing a subset of nodes.
	largeClusterHint := ""
	if mode == ViewNodes && totalNodes > largeClusterThreshold && nodeLimit > 0 && nodeLimit < totalNodes {
		largeClusterHint = fmt.Sprintf(
			" │ [Large cluster: showing %d of %d nodes](fg:yellow)",
			min(nodeLimit, totalNodes), totalNodes,
		)
	}

	// Add context and cloud summary (similar to static view headers)
	contextInfo := ""
	if contextName != "" {
		contextInfo = fmt.Sprintf(" │ [Context:](fg:cyan,mod:bold) [%s](fg:white,mod:bold)", contextName)
	}
	cloudInfo := ""
	if cloudProvider != "" {
		cloudInfo = fmt.Sprintf(" │ [Cloud:](fg:cyan,mod:bold) [%s](fg:white,mod:bold)", cloudProvider)
		if cloudCluster != "" {
			cloudInfo += fmt.Sprintf(" │ [Cluster:](fg:cyan,mod:bold) [%s](fg:white)", cloudCluster)
		}
	}

	info := namespaceInfo + viewingInfo + largeClusterHint + contextInfo + cloudInfo
	if stats.TotalItems == 0 {
		// Without usage (Deployments, GPUs, efficiency, or no metrics-server)
		// there is nothing to summarize; showing 0% would be wrong.
		summary.Text = strings.TrimPrefix(info, " │")
	} else {
		summary.Text = fmt.Sprintf(
			" Status: %s %s %s │ CPU: %s %.0f%% │ Mem: %s %.0f%%%s",
			healthIcon, warnIcon, critIcon,
			cpuBar, stats.AvgCPUUsage,
			memBar, stats.AvgMemUsage,
			info,
		)
	}

	summary.SetRect(0, 0, width, 3)
	return summary
}

// makeColoredBar creates a colored progress bar string for termui
func makeColoredBar(percentage float64, width int) string {
	if percentage > 100 {
		percentage = 100
	}
	if percentage < 0 {
		percentage = 0
	}

	filled := int((percentage / 100) * float64(width))
	empty := width - filled

	var color string
	switch {
	case percentage >= thresholdHigh:
		color = "red"
	case percentage >= thresholdMedium:
		color = "yellow"
	case percentage >= thresholdLow:
		color = "yellow"
	default:
		color = "green"
	}

	filledStr := ""
	for i := 0; i < filled; i++ {
		filledStr += "█"
	}
	emptyStr := ""
	for i := 0; i < empty; i++ {
		emptyStr += "░"
	}

	return fmt.Sprintf("[%s](fg:%s)[%s](fg:black)", filledStr, color, emptyStr)
}

// applyRowColors applies color coding to table rows based on utilization
func applyRowColors(table *widgets.Table, metrics []ResourceMetrics, showBars bool) {
	multiplier := getRowMultiplier(showBars)

	for i, m := range metrics {
		rowIdx := (i * multiplier) + 1 // +1 for header

		cpuPct := safePercentage(m.CPUUsage, m.CPUCapacity)
		memPct := safePercentage(m.MemUsage, m.MemCapacity)
		maxPct := cpuPct
		if memPct > maxPct {
			maxPct = memPct
		}

		var style ui.Style
		switch {
		case maxPct >= thresholdHigh:
			style = ui.NewStyle(ui.ColorRed)
		case maxPct >= thresholdMedium:
			style = ui.NewStyle(ui.ColorYellow)
		default:
			style = ui.NewStyle(ui.ColorWhite)
		}

		table.RowStyles[rowIdx] = style
	}
}

// getRowMultiplier returns 2 if progress bars are shown (data + bar rows), 1 otherwise
func getRowMultiplier(showBars bool) int {
	if showBars {
		return 2
	}
	return 1
}

// safePercentage calculates percentage safely handling zero capacity
func safePercentage(value, capacity float64) float64 {
	if capacity == 0 {
		return 0
	}
	return (value / capacity) * 100
}

// addProgressBars adds visual progress bars under resource values
func addProgressBars(
	data [][]string,
	metrics []ResourceMetrics,
	showPercentages bool,
	baseColCount int,
	viewMode ViewMode,
) [][]string {
	if len(data) == 0 || len(metrics) == 0 {
		return data
	}

	result := make([][]string, 0, len(data)*2)

	for i, row := range data {
		result = append(result, row)

		if i >= len(metrics) {
			continue
		}

		m := metrics[i]
		bars := make([]string, len(row))

		// Initialize all bars as empty
		for j := range bars {
			bars[j] = ""
		}

		// baseColCount tells us where resource columns start
		// For namespace view: NAMESPACE (1 col) -> resources start at col 1
		// For node view: NODE, STATUS (2 cols) + optional cols -> resources start after baseColCount
		// For deployment view: only add bars to CPU and MEM columns (not replica columns)
		if viewMode == ViewDeployments {
			// Deployments: only bars on CPU and MEM columns (indices 2 and 3)
			// DEPLOYMENT, STATUS, CPU REQ/LIM, MEM REQ/LIM, REPLICAS, READY, AVAILABLE
			if len(row) >= 4 {
				bars[2] = makeProgressBar(m.CPURequest, m.CPULimit, 10, showPercentages)
				bars[3] = makeProgressBar(m.MemRequest, m.MemLimit, 10, showPercentages)
			}
		} else {
			// Other views: bars on all resource columns
			resourceStartCol := baseColCount

			// Only add progress bars to resource columns (CPU and Memory)
			// We expect at least 4 resource columns after baseColCount
			if len(row) >= resourceStartCol+4 {
				// CPU Allocated bar
				bars[resourceStartCol] = makeProgressBar(m.CPURequest, m.CPUCapacity, 10, showPercentages)
				// CPU Usage bar
				if !m.NoUsage {
					bars[resourceStartCol+1] = makeProgressBar(m.CPUUsage, m.CPUCapacity, 10, showPercentages)
				}
				// Memory Allocated bar
				bars[resourceStartCol+2] = makeProgressBar(m.MemRequest, m.MemCapacity, 10, showPercentages)
				// Memory Usage bar
				if !m.NoUsage {
					bars[resourceStartCol+3] = makeProgressBar(m.MemUsage, m.MemCapacity, 10, showPercentages)
				}
			}
		}

		result = append(result, bars)
	}

	return result
}

// makeProgressBar creates a visual progress bar with color indicator
func makeProgressBar(value, maxValue float64, width int, showPercentage bool) string {
	if maxValue == 0 {
		if showPercentage {
			return "  0%"
		}
		return ""
	}

	percentage := (value / maxValue) * 100
	if percentage > 100 {
		percentage = 100
	}

	filled := int((percentage / 100) * float64(width))
	if filled > width {
		filled = width
	}

	// Color indicator based on percentage
	colorIndicator := getColorIndicator(percentage)

	bar := ""
	// Use block characters for a smooth gradient effect
	for i := 0; i < width; i++ {
		if i < filled {
			bar += "█"
		} else {
			bar += "░"
		}
	}

	if showPercentage {
		return fmt.Sprintf("%s%s %3.0f%%", colorIndicator, bar, percentage)
	}
	return colorIndicator + bar
}

// getColorIndicator returns a color indicator character based on percentage
func getColorIndicator(percentage float64) string {
	switch {
	case percentage >= thresholdHigh:
		return "🔴"
	case percentage >= thresholdMedium:
		return "🟡"
	case percentage >= thresholdLow:
		return "🟢"
	default:
		return "🟢"
	}
}

// getStatusIcon returns an appropriate status icon for a given status string
func getStatusIcon(status string) string {
	switch status {
	case "Running":
		return statusRunning + " "
	case "Pending":
		return statusPending + " "
	case "Failed", "Error", "CrashLoopBackOff", "ImagePullBackOff", "ErrImagePull",
		"OOMKilled", "CreateContainerConfigError", "Evicted":
		return statusFailed + " "
	case podStatusTerminating:
		return statusPending + " "
	case nodeStatusReady:
		return statusReady + " "
	case nodeStatusNotReady:
		return statusNotReady + " "
	default:
		return ""
	}
}
