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
	thresholdLow      = 50.0
	thresholdMedium   = 75.0
	thresholdHigh     = 90.0
	thresholdCritical = 100.0
)

func updateDisplay(ctx context.Context, k8sClient kubernetes.Interface, state *LiveState) error {
	termWidth, termHeight := ui.TerminalDimensions()

	header, data, metrics, err := fetchViewData(ctx, k8sClient, state)
	// Forget memoized resources of pods that are gone.
	core.SweepPodResourceCache()
	if err != nil {
		return err
	}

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

	// Update table
	state.table.Rows = append([][]string{header}, data...)
	state.table.ColumnWidths = nil // equal widths
	if state.efficiencyActive() {
		state.table.ColumnWidths = efficiencyColumnWidths(termWidth-2, len(header))
	}
	state.table.TextStyle = ui.NewStyle(ui.ColorWhite)
	state.table.RowSeparator = false
	state.table.BorderStyle = ui.NewStyle(ui.ColorCyan)
	state.table.SetRect(0, summaryHeight, termWidth, tableHeight+summaryHeight)
	state.table.RowStyles[0] = ui.NewStyle(ui.ColorWhite, ui.ColorBlack, ui.ModifierBold)

	// Apply row coloring based on utilization (skip for deployments, GPUs and
	// efficiency - they don't have usage metrics per row)
	if state.mode != ViewDeployments && state.mode != ViewGPUs && !state.efficiencyActive() {
		applyRowColors(state.table, metrics, state.showBars)
	} else {
		// Clear any previous row styles for deployments
		for i := 1; i < len(state.table.Rows); i++ {
			delete(state.table.RowStyles, i)
		}
	}

	// Highlight selected namespace row if in namespace view
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		rowMultiplier := getRowMultiplier(state.showBars && !state.efficiencyActive())
		selectedRow := (state.selectedNamespaceIndex * rowMultiplier) + 1 // +1 for header
		if selectedRow < len(state.table.Rows) {
			state.table.RowStyles[selectedRow] = ui.NewStyle(ui.ColorBlack, ui.ColorCyan, ui.ModifierBold)
		}
	}

	// Render summary bar at the top (if not compact)
	if !state.compactMode {
		renderSummaryBar(
			summaryStats, termWidth, state.mode, state.selectedNamespace,
			state.nodeLimit, state.podLimit, state.totalNodes, state.totalPods,
			state.contextName, state.cloudProvider, state.cloudCluster,
		)
	}

	// Update status bar with limit information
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

	state.statusBar.Text = fmt.Sprintf(" %s | Updated: %s%s%s%s%s | [?]Settings [q]Quit",
		modeStr,
		state.lastUpdate.Format("15:04:05"),
		viewingInfo,
		filterInfo,
		sortInfo,
		dirtyIndicator)
	state.statusBar.Border = false
	state.statusBar.SetRect(0, tableHeight+summaryHeight+2, termWidth, tableHeight+summaryHeight+3)

	// Position and render shortcuts bar
	state.menuBar.SetRect(0, tableHeight+summaryHeight, termWidth, tableHeight+summaryHeight+1)

	// Render base UI
	ui.Render(state.table, state.menuBar, state.statusBar)

	// Render modal overlay if open
	if state.showSettingsModal {
		if state.settingsModal == nil || state.modalDirty {
			state.settingsModal = createSettingsModal(state, termWidth, termHeight)
		}
		ui.Render(state.settingsModal)

		// Render confirmation dialog if needed
		if state.showConfirmDiscard {
			confirmDialog := createConfirmDialog(termWidth, termHeight)
			ui.Render(confirmDialog)
		}
	}

	return nil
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

// renderSummaryBar renders a summary bar at the top of the screen
func renderSummaryBar(
	stats SummaryStats, width int, mode ViewMode, selectedNamespace string,
	nodeLimit, podLimit, totalNodes, totalPods int,
	contextName, cloudProvider, cloudCluster string,
) {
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
	ui.Render(summary)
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
