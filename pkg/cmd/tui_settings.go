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
	"fmt"

	ui "github.com/gizak/termui/v3"
	"github.com/gizak/termui/v3/widgets"
)

const (
	checkboxChecked   = "[✓]"
	checkboxUnchecked = "[ ]"

	// Labels of the settings rows that ←/→ adjust.
	settingNodeLimit = "Node Limit (←/→ adjust)"
	settingPodLimit  = "Pod Limit (←/→ adjust)"
)

// settingsOverlay builds the settings panel, with the discard confirmation
// over it when that is showing, for the terminal size in state. It returns
// nil when the panel is closed.
func settingsOverlay(state *TUIState) []ui.Drawable {
	if !state.showSettingsModal {
		return nil
	}
	overlay := []ui.Drawable{createSettingsModal(state, state.termWidth, state.termHeight)}
	if state.showConfirmDiscard {
		overlay = append(overlay, createConfirmDialog(state.termWidth, state.termHeight))
	}
	return overlay
}

// initPendingState copies current settings to pending state when modal opens.
func initPendingState(state *TUIState) {
	state.pendingShowBars = state.showBars
	state.pendingShowPercentages = state.showPercentages
	state.pendingCompactMode = state.compactMode
	state.pendingShowRawResources = state.showRawResources
	state.pendingShowCloudInfo = state.showCloudInfo
	state.pendingShowNodeVersion = state.showNodeVersion
	state.pendingShowNodeAge = state.showNodeAge
	state.pendingShowNodeGroup = state.showNodeGroup
	state.pendingShowGPU = state.showGPU
	state.pendingFilterNodeGroup = state.filterNodeGroup
	state.pendingFilterCapacity = state.filterCapacityType
	state.pendingSortMode = state.sortMode
	state.pendingNodeLimit = state.nodeLimit
	state.pendingPodLimit = state.podLimit
}

// applyPendingState copies pending settings to current state and saves.
func applyPendingState(state *TUIState) {
	state.showBars = state.pendingShowBars
	state.showPercentages = state.pendingShowPercentages
	state.compactMode = state.pendingCompactMode
	state.showRawResources = state.pendingShowRawResources
	state.showCloudInfo = state.pendingShowCloudInfo
	state.showNodeVersion = state.pendingShowNodeVersion
	state.showNodeAge = state.pendingShowNodeAge
	state.showNodeGroup = state.pendingShowNodeGroup
	state.showGPU = state.pendingShowGPU
	state.filterNodeGroup = state.pendingFilterNodeGroup
	state.filterCapacityType = state.pendingFilterCapacity
	state.sortMode = state.pendingSortMode
	state.nodeLimit = state.pendingNodeLimit
	state.podLimit = state.pendingPodLimit

	saveSettings(tuiSettings(state))
	state.modalDirty = false
}

// Config keys of the TUI settings that have a command-line flag of the same
// name. A flag given on the command line overrides the saved setting.
const (
	configSortBy    = "sort-by"
	configNodeLimit = "node-limit"
	configPodLimit  = "pod-limit"
)

// tuiSettings returns every setting the settings panel saves, by config key.
func tuiSettings(state *TUIState) map[string]any {
	return map[string]any{
		"show-bars":            state.showBars,
		"show-percentages":     state.showPercentages,
		"compact-mode":         state.compactMode,
		"show-raw-resources":   state.showRawResources,
		"show-cloud-provider":  state.showCloudInfo,
		"show-node-version":    state.showNodeVersion,
		"show-node-age":        state.showNodeAge,
		"show-node-group":      state.showNodeGroup,
		"show-gpu":             state.showGPU,
		"filter-node-group":    state.filterNodeGroup,
		"filter-capacity-type": state.filterCapacityType,
		configSortBy:           getSortModeString(state.sortMode),
		configNodeLimit:        state.nodeLimit,
		configPodLimit:         state.podLimit,
	}
}

// settingsModalChrome is the number of terminal lines the settings modal uses
// besides its scrolling rows: two borders, the pinned header row, and a
// one-line margin above and below.
const settingsModalChrome = 5

// settingsVisibleRows returns how many settings rows (excluding the pinned
// header) fit on screen. dataRows is the number of rows after the header.
func settingsVisibleRows(termHeight, dataRows int) int {
	visible := termHeight - settingsModalChrome
	if visible < 1 {
		visible = 1
	}
	if visible > dataRows {
		visible = dataRows
	}
	return visible
}

// isSelectableSettingsRow reports whether a settings row is an actual setting
// rather than the header, a blank spacer, or a category title.
func isSelectableSettingsRow(row []string) bool {
	return len(row) > 1 && row[1] != "" && row[0] == ""
}

// updateModalScroll adjusts the scroll offset so the selected row stays
// visible. Offsets index the rows after the pinned header (allRows[1:]).
func updateModalScroll(state *TUIState, allRows [][]string, visibleRows int) {
	dataRows := len(allRows) - 1
	selected := state.modalSelectedRow - 1
	if selected < state.modalScrollOffset {
		state.modalScrollOffset = selected
		// Scrolling back to the first setting: show its category title too.
		firstSetting := true
		for i := 1; i < state.modalSelectedRow; i++ {
			if isSelectableSettingsRow(allRows[i]) {
				firstSetting = false
				break
			}
		}
		if firstSetting {
			state.modalScrollOffset = 0
		}
	}
	if selected >= state.modalScrollOffset+visibleRows {
		state.modalScrollOffset = selected - visibleRows + 1
	}
	if state.modalScrollOffset > dataRows-visibleRows {
		state.modalScrollOffset = dataRows - visibleRows
	}
	if state.modalScrollOffset < 0 {
		state.modalScrollOffset = 0
	}
}

// buildSettingsRows creates the table rows for the settings modal.
func buildSettingsRows(state *TUIState) [][]string {
	rows := [][]string{
		{"Category", "Setting", "Value"},
		{},
		{"[Display Options](fg:cyan,mod:bold)", "", ""},
		{"", "Progress Bars", boolToCheckbox(state.pendingShowBars)},
		{"", "Percentages", boolToCheckbox(state.pendingShowPercentages)},
		{"", "Compact Mode", boolToCheckbox(state.pendingCompactMode)},
		{"", "Raw Resources", boolToCheckbox(state.pendingShowRawResources)},
		{},
		{"[Node Columns](fg:cyan,mod:bold)", "", ""},
		{"", "Cloud Provider Info", boolToCheckbox(state.pendingShowCloudInfo)},
		{"", "Node Version", boolToCheckbox(state.pendingShowNodeVersion)},
		{"", "Node Age", boolToCheckbox(state.pendingShowNodeAge)},
		{"", "Node Group/Pool", boolToCheckbox(state.pendingShowNodeGroup)},
		{"", "GPU Resources", boolToCheckbox(state.pendingShowGPU)},
		{},
		{"[Sorting](fg:cyan,mod:bold)", "", ""},
		{"", "Sort by Status", sortModeRadio(state.pendingSortMode, SortByStatus)},
		{"", "Sort by Name", sortModeRadio(state.pendingSortMode, SortByName)},
		{"", "Sort by CPU", sortModeRadio(state.pendingSortMode, SortByCPU)},
		{"", "Sort by Memory", sortModeRadio(state.pendingSortMode, SortByMemory)},
		{},
		{"[Limits](fg:cyan,mod:bold)", "", ""},
		{"", settingNodeLimit, fmt.Sprintf("%d", state.pendingNodeLimit)},
		{"", settingPodLimit, fmt.Sprintf("%d", state.pendingPodLimit)},
		{},
		{"[Filters](fg:cyan,mod:bold)", "", ""},
		{"", "Node Group Filter", filterValue(state.pendingFilterNodeGroup)},
		{"", "Capacity Type Filter", filterValue(state.pendingFilterCapacity)},
	}
	return rows
}

// boolToCheckbox converts boolean to checkbox symbol. The trailing space is
// needed because termui's style parser drops a "]" at the end of cell text,
// which rendered "[✓]" as "[✓".
func boolToCheckbox(b bool) string {
	if b {
		return checkboxChecked + " "
	}
	return checkboxUnchecked + " "
}

// sortModeRadio returns radio button symbol for sort mode.
func sortModeRadio(current, target SortMode) string {
	if current == target {
		return "●"
	}
	return "○"
}

// filterValue formats filter value for display. As in boolToCheckbox, the
// trailing space keeps termui from dropping the closing bracket.
func filterValue(s string) string {
	if s == "" {
		return "[none] "
	}
	return fmt.Sprintf("[%s] ", s)
}

// createSettingsModal creates the settings modal table widget.
func createSettingsModal(state *TUIState, termWidth, termHeight int) *widgets.Table {
	table := widgets.NewTable()

	// Styling
	table.Border = true
	table.BorderStyle = ui.NewStyle(ui.ColorCyan)

	// One terminal line per row, so the row count below matches the height.
	table.RowSeparator = false

	// The header row stays pinned; the rows below it scroll.
	allRows := buildSettingsRows(state)
	dataRows := len(allRows) - 1
	visibleRows := settingsVisibleRows(termHeight, dataRows)
	updateModalScroll(state, allRows, visibleRows)

	start := 1 + state.modalScrollOffset
	table.Rows = append([][]string{allRows[0]}, allRows[start:start+visibleRows]...)

	// Title with the selected setting's position when the list scrolls.
	scrollInfo := ""
	if dataRows > visibleRows {
		position, count := 0, 0
		for i, row := range allRows {
			if isSelectableSettingsRow(row) {
				count++
				if i == state.modalSelectedRow {
					position = count
				}
			}
		}
		scrollInfo = fmt.Sprintf(" (%d/%d)", position, count)
	}
	table.Title = fmt.Sprintf(" ⚙️  Settings%s - ↑↓ Navigate | Space Select | ←→ Adjust | s Save | Esc Cancel ",
		scrollInfo)
	table.TitleStyle = ui.NewStyle(ui.ColorCyan, ui.ColorBlack, ui.ModifierBold)

	// Center the modal
	modalWidth := 75
	modalHeight := visibleRows + 3 // header row + 2 borders
	modalX := max((termWidth-modalWidth)/2, 0)
	modalY := max((termHeight-modalHeight)/2, 0)
	table.SetRect(modalX, modalY, modalX+modalWidth, modalY+modalHeight)

	// Column widths
	table.ColumnWidths = []int{20, 35, 15}

	// Style header row
	table.RowStyles[0] = ui.NewStyle(ui.ColorWhite, ui.ColorBlack, ui.ModifierBold)

	// Highlight the selected row. Table row 0 is the pinned header, so the
	// selected row's table index is its allRows index minus the scroll offset.
	selectedIdx := state.modalSelectedRow - state.modalScrollOffset
	if selectedIdx > 0 && selectedIdx < len(table.Rows) {
		if isSelectableSettingsRow(allRows[state.modalSelectedRow]) {
			table.RowStyles[selectedIdx] = ui.NewStyle(ui.ColorBlack, ui.ColorCyan, ui.ModifierBold)
		}
	}

	table.TextStyle = ui.NewStyle(ui.ColorWhite)

	return table
}

// createConfirmDialog creates a confirmation dialog for unsaved changes.
func createConfirmDialog(termWidth, termHeight int) *widgets.Paragraph {
	dialog := widgets.NewParagraph()

	dialog.Border = true
	dialog.BorderStyle = ui.NewStyle(ui.ColorYellow)
	dialog.Title = " ⚠ Confirm "
	dialog.TitleStyle = ui.NewStyle(ui.ColorYellow, ui.ColorBlack, ui.ModifierBold)

	dialog.Text = "[Discard unsaved changes?](fg:yellow,mod:bold)\n\n" +
		"[Y] Yes, discard\n" +
		"[N] No, return to settings"

	// Center the dialog
	dialogWidth := 50
	dialogHeight := 7
	dialogX := (termWidth - dialogWidth) / 2
	dialogY := (termHeight - dialogHeight) / 2
	dialog.SetRect(dialogX, dialogY, dialogX+dialogWidth, dialogY+dialogHeight)

	return dialog
}

// handleModalEvent processes keyboard events when settings modal is open.
func handleModalEvent(e ui.Event, state *TUIState) {
	termHeight := state.termHeight
	allRows := buildSettingsRows(state)
	totalRows := len(allRows)
	visibleRows := settingsVisibleRows(termHeight, totalRows-1)

	// nearestSetting returns row if it is a setting, else the first setting
	// from row in direction, else fallback.
	nearestSetting := func(row, direction, fallback int) int {
		for i := row; i >= 0 && i < totalRows; i += direction {
			if isSelectableSettingsRow(allRows[i]) {
				return i
			}
		}
		return fallback
	}
	// findNextSelectableRow returns the setting after (or before) current.
	findNextSelectableRow := func(current, direction int) int {
		return nearestSetting(current+direction, direction, current)
	}

	switch e.ID {
	case "<Escape>", "q", "Q":
		if state.modalDirty {
			state.showConfirmDiscard = true
		} else {
			state.showSettingsModal = false
		}

	case "s", "S":
		applyPendingState(state)
		state.showSettingsModal = false

	case "<Up>":
		state.modalSelectedRow = findNextSelectableRow(state.modalSelectedRow, -1)
		updateModalScroll(state, allRows, visibleRows)

	case "<Down>":
		state.modalSelectedRow = findNextSelectableRow(state.modalSelectedRow, 1)
		updateModalScroll(state, allRows, visibleRows)

	// A page up or down lands on the setting a page away, or the nearest one
	// back towards where it started.
	case "<PageUp>":
		target := max(state.modalSelectedRow-visibleRows, 0)
		state.modalSelectedRow = nearestSetting(target, 1, state.modalSelectedRow)
		updateModalScroll(state, allRows, visibleRows)

	case "<PageDown>":
		target := min(state.modalSelectedRow+visibleRows, totalRows-1)
		state.modalSelectedRow = nearestSetting(target, -1, state.modalSelectedRow)
		updateModalScroll(state, allRows, visibleRows)

	case "<Space>", "<Enter>":
		// Toggle setting at selected row
		toggleModalSetting(state, allRows[state.modalSelectedRow])

	case "<Left>":
		// Decrease limits
		adjustModalLimit(state, allRows[state.modalSelectedRow], -10)

	case "<Right>":
		// Increase limits
		adjustModalLimit(state, allRows[state.modalSelectedRow], 10)
	}
}

// toggleModalSetting toggles a setting in the modal based on the selected row.
func toggleModalSetting(state *TUIState, row []string) {
	if len(row) < 2 || row[1] == "" {
		return
	}

	settingName := row[1]
	switch settingName {
	case "Progress Bars":
		state.pendingShowBars = !state.pendingShowBars
		state.modalDirty = true
	case "Percentages":
		state.pendingShowPercentages = !state.pendingShowPercentages
		state.modalDirty = true
	case "Compact Mode":
		state.pendingCompactMode = !state.pendingCompactMode
		state.modalDirty = true
	case "Raw Resources":
		state.pendingShowRawResources = !state.pendingShowRawResources
		state.modalDirty = true
	case "Cloud Provider Info":
		state.pendingShowCloudInfo = !state.pendingShowCloudInfo
		state.modalDirty = true
	case "Node Version":
		state.pendingShowNodeVersion = !state.pendingShowNodeVersion
		state.modalDirty = true
	case "Node Age":
		state.pendingShowNodeAge = !state.pendingShowNodeAge
		state.modalDirty = true
	case "Node Group/Pool":
		state.pendingShowNodeGroup = !state.pendingShowNodeGroup
		state.modalDirty = true
	case "GPU Resources":
		state.pendingShowGPU = !state.pendingShowGPU
		state.modalDirty = true
	case "Sort by Status":
		state.pendingSortMode = SortByStatus
		state.modalDirty = true
	case "Sort by Name":
		state.pendingSortMode = SortByName
		state.modalDirty = true
	case "Sort by CPU":
		state.pendingSortMode = SortByCPU
		state.modalDirty = true
	case "Sort by Memory":
		state.pendingSortMode = SortByMemory
		state.modalDirty = true
	}
}

// adjustModalLimit adjusts node or pod limit in the modal.
func adjustModalLimit(state *TUIState, row []string, delta int) {
	if len(row) < 2 {
		return
	}

	switch row[1] {
	case settingNodeLimit:
		state.pendingNodeLimit += delta
		if state.pendingNodeLimit < 10 {
			state.pendingNodeLimit = 10
		}
		if state.pendingNodeLimit > 1000 {
			state.pendingNodeLimit = 1000
		}
		state.modalDirty = true
	case settingPodLimit:
		state.pendingPodLimit += delta
		if state.pendingPodLimit < 10 {
			state.pendingPodLimit = 10
		}
		if state.pendingPodLimit > 10000 {
			state.pendingPodLimit = 10000
		}
		state.modalDirty = true
	}
}

// handleConfirmEvent processes keyboard events for the confirmation dialog.
func handleConfirmEvent(e ui.Event, state *TUIState) {
	switch e.ID {
	case "y", "Y":
		// Discard changes and close modal
		state.showConfirmDiscard = false
		state.showSettingsModal = false
		state.modalDirty = false
	case "n", "N", "<Escape>":
		// Return to modal
		state.showConfirmDiscard = false
	}
}
