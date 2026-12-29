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

	ui "github.com/gizak/termui/v3"
	"github.com/spf13/viper"
)

// viewModeKeys maps keys to the views they switch to (except "n", which also
// resets the namespace selection).
var viewModeKeys = map[string]ViewMode{
	"p": ViewPods,
	"o": ViewNodes,
	"d": ViewDeployments,
	"G": ViewGPUs,
}

// toggleKeys maps keys to the display setting each turns on or off, and the
// config key the setting is saved under.
var toggleKeys = map[string]struct {
	setting func(*TUIState) *bool
	config  string
}{
	"b": {func(s *TUIState) *bool { return &s.showBars }, "show-bars"},
	"%": {func(s *TUIState) *bool { return &s.showPercentages }, "show-percentages"},
	"c": {func(s *TUIState) *bool { return &s.compactMode }, "compact-mode"},
	"r": {func(s *TUIState) *bool { return &s.showRawResources }, "show-raw-resources"},
	"u": {func(s *TUIState) *bool { return &s.showGPU }, "show-gpu"},
	"w": {func(s *TUIState) *bool { return &s.showCloudInfo }, "show-cloud-provider"},
	"v": {func(s *TUIState) *bool { return &s.showNodeVersion }, "show-node-version"},
	"a": {func(s *TUIState) *bool { return &s.showNodeAge }, "show-node-age"},
	"g": {func(s *TUIState) *bool { return &s.showNodeGroup }, "show-node-group"},
}

// sortKeys maps the number keys to sort modes.
var sortKeys = map[string]SortMode{
	"1": SortByStatus,
	"2": SortByName,
	"3": SortByCPU,
	"4": SortByMemory,
}

// handleUIEvent applies a key press or resize to the state and says what to
// draw next. It draws nothing itself.
func handleUIEvent(ctx context.Context, e ui.Event, state *TUIState) tuiAction {
	// A resize redraws everything at the new size, settings panel included.
	if e.ID == "<Resize>" {
		return actionRefresh
	}

	// The confirmation dialog, then the settings panel, take keys first.
	if state.showConfirmDiscard {
		handleConfirmEvent(e, state)
		return settingsAction(state)
	}
	if state.showSettingsModal {
		handleModalEvent(e, state)
		return settingsAction(state)
	}

	// Display toggles and sort keys are saved to the config file.
	if toggle, ok := toggleKeys[e.ID]; ok {
		setting := toggle.setting(state)
		*setting = !*setting
		viper.Set(toggle.config, *setting)
		writeConfigSafe()
		return actionRefresh
	}
	if mode, ok := sortKeys[e.ID]; ok {
		state.sortMode = mode
		viper.Set("sort-by", getSortModeString(mode))
		writeConfigSafe()
		return actionRefresh
	}

	// Main UI event handling
	switch e.ID {
	case "q", "<C-c>":
		return actionQuit
	case "?", "h":
		// Open settings modal
		initPendingState(state)
		state.showSettingsModal = true
		state.modalSelectedRow = 3 // First selectable row (Progress Bars)
		state.modalScrollOffset = 0
		// Draw just the panel, without fetching data
		return actionRedrawSettings
	case "n":
		state.mode = ViewNamespaces
		state.selectedNamespace = ""
		state.selectedNamespaceIndex = 0
	case "p", "o", "d", "G":
		state.mode = viewModeKeys[e.ID]
	case "e":
		if supportsEfficiency(state.mode) {
			state.showEfficiency = !state.showEfficiency
		}
	case "<Up>":
		handleUpArrow(state)
	case "<Down>":
		handleDownArrow(state)
	case "<Enter>":
		handleEnterKey(state)
	case "<Left>":
		handleLeftArrow(ctx, state)
	case "<Right>":
		handleRightArrow(ctx, state)
	}
	return actionRefresh
}

// settingsAction redraws just the settings panel while it stays open, and
// the whole screen once it closes, so that the panel goes away and saved
// settings show at once.
func settingsAction(state *TUIState) tuiAction {
	if state.showSettingsModal {
		return actionRedrawSettings
	}
	return actionRefresh
}

// handleUpArrow handles up arrow key navigation in namespace view.
func handleUpArrow(state *TUIState) {
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		if state.selectedNamespaceIndex > 0 {
			state.selectedNamespaceIndex--
		}
	}
}

// handleDownArrow handles down arrow key navigation in namespace view.
func handleDownArrow(state *TUIState) {
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		if state.selectedNamespaceIndex < len(state.namespaceList)-1 {
			state.selectedNamespaceIndex++
		}
	}
}

// handleEnterKey handles enter key to select namespace and switch to pods view.
func handleEnterKey(state *TUIState) {
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		state.selectedNamespace = state.namespaceList[state.selectedNamespaceIndex]
		state.mode = ViewPods
	}
}

// handleLeftArrow handles left arrow key to cycle to previous namespace.
func handleLeftArrow(ctx context.Context, state *TUIState) {
	if state.mode == ViewPods || state.mode == ViewDeployments {
		state.selectedNamespace = getPreviousNamespace(ctx, state.lister, state.selectedNamespace)
	}
}

// handleRightArrow handles right arrow key to cycle to next namespace.
func handleRightArrow(ctx context.Context, state *TUIState) {
	if state.mode == ViewPods || state.mode == ViewDeployments {
		state.selectedNamespace = getNextNamespace(ctx, state.lister, state.selectedNamespace)
	}
}

// getPreviousNamespace returns the namespace before current in sorted order,
// wrapping around.
func getPreviousNamespace(ctx context.Context, lister clusterLister, current string) string {
	return adjacentNamespace(ctx, lister, current, -1)
}

// getNextNamespace returns the namespace after current in sorted order,
// wrapping around.
func getNextNamespace(ctx context.Context, lister clusterLister, current string) string {
	return adjacentNamespace(ctx, lister, current, 1)
}

func adjacentNamespace(ctx context.Context, lister clusterLister, current string, step int) string {
	names, err := lister.ListNamespaces(ctx)
	if err != nil || len(names) == 0 {
		return current
	}
	for i, name := range names {
		if name == current {
			return names[(i+step+len(names))%len(names)]
		}
	}
	return names[0]
}
