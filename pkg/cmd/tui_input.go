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
	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"k8s.io/client-go/kubernetes"
)

// handleUIEvent processes UI events and returns true if the app should exit.
// viewModeKeys maps keys to the views they switch to (except "n", which also
// resets the namespace selection).
var viewModeKeys = map[string]ViewMode{
	"p": ViewPods,
	"o": ViewNodes,
	"d": ViewDeployments,
	"G": ViewGPUs,
}

func handleUIEvent(ctx context.Context, e ui.Event, k8sClient kubernetes.Interface, state *LiveState) bool {
	// Handle confirmation dialog first if active
	if state.showConfirmDiscard {
		handleConfirmEvent(e, state)
		// Only re-render modal and confirmation, don't fetch data
		updateModalDisplay(state)
		return false
	}

	// Handle settings modal if active
	if state.showSettingsModal {
		handleModalEvent(e, state)
		// Only re-render modal, don't fetch data from Kubernetes
		updateModalDisplay(state)
		return false
	}

	// Main UI event handling
	switch e.ID {
	case "q", "<C-c>":
		return true
	case "?", "h":
		// Open settings modal
		initPendingState(state)
		state.showSettingsModal = true
		state.modalSelectedRow = 3 // First selectable row (Progress Bars)
		state.modalScrollOffset = 0
		// Render modal immediately without fetching data
		updateModalDisplay(state)
		return false
	case "n":
		state.mode = ViewNamespaces
		state.selectedNamespace = ""
		state.selectedNamespaceIndex = 0
	case "p", "o", "d", "G":
		state.mode = viewModeKeys[e.ID]
	case "b":
		state.showBars = !state.showBars
		viper.Set("show-bars", state.showBars)
		writeConfigSafe()
	case "%":
		state.showPercentages = !state.showPercentages
		viper.Set("show-percentages", state.showPercentages)
		writeConfigSafe()
	case "c":
		state.compactMode = !state.compactMode
		viper.Set("compact-mode", state.compactMode)
		writeConfigSafe()
	case "r":
		state.showRawResources = !state.showRawResources
		viper.Set("show-raw-resources", state.showRawResources)
		writeConfigSafe()
	case "u":
		state.showGPU = !state.showGPU
		viper.Set("show-gpu", state.showGPU)
		writeConfigSafe()
	case "e":
		if supportsEfficiency(state.mode) {
			state.showEfficiency = !state.showEfficiency
		}
	case "w":
		state.showCloudInfo = !state.showCloudInfo
		viper.Set("show-cloud-provider", state.showCloudInfo)
		writeConfigSafe()
	case "v":
		state.showNodeVersion = !state.showNodeVersion
		viper.Set("show-node-version", state.showNodeVersion)
		writeConfigSafe()
	case "a":
		state.showNodeAge = !state.showNodeAge
		viper.Set("show-node-age", state.showNodeAge)
		writeConfigSafe()
	case "g":
		state.showNodeGroup = !state.showNodeGroup
		viper.Set("show-node-group", state.showNodeGroup)
		writeConfigSafe()
	case "1":
		state.sortMode = SortByStatus
		viper.Set("sort-by", "status")
		writeConfigSafe()
	case "2":
		state.sortMode = SortByName
		viper.Set("sort-by", sortByName)
		writeConfigSafe()
	case "3":
		state.sortMode = SortByCPU
		viper.Set("sort-by", sortByCPU)
		writeConfigSafe()
	case "4":
		state.sortMode = SortByMemory
		viper.Set("sort-by", sortByMemory)
		writeConfigSafe()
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
	case "<Resize>":
		// Handle terminal resize - update modal if open
		if state.showSettingsModal {
			updateModalDisplay(state)
			return false
		}
	}

	if err := updateDisplay(ctx, k8sClient, state); err != nil {
		log.Errorf("Failed to update display: %v", err)
	}
	return false
}

// handleUpArrow handles up arrow key navigation in namespace view.
func handleUpArrow(state *LiveState) {
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		if state.selectedNamespaceIndex > 0 {
			state.selectedNamespaceIndex--
		}
	}
}

// handleDownArrow handles down arrow key navigation in namespace view.
func handleDownArrow(state *LiveState) {
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		if state.selectedNamespaceIndex < len(state.namespaceList)-1 {
			state.selectedNamespaceIndex++
		}
	}
}

// handleEnterKey handles enter key to select namespace and switch to pods view.
func handleEnterKey(state *LiveState) {
	if state.mode == ViewNamespaces && len(state.namespaceList) > 0 {
		state.selectedNamespace = state.namespaceList[state.selectedNamespaceIndex]
		state.mode = ViewPods
	}
}

// handleLeftArrow handles left arrow key to cycle to previous namespace.
func handleLeftArrow(ctx context.Context, state *LiveState) {
	if state.mode == ViewPods || state.mode == ViewDeployments {
		state.selectedNamespace = getPreviousNamespace(ctx, state.lister, state.selectedNamespace)
	}
}

// handleRightArrow handles right arrow key to cycle to next namespace.
func handleRightArrow(ctx context.Context, state *LiveState) {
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
