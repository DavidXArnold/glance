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
	"time"

	"gitlab.com/davidxarnold/glance/pkg/cloud"
)

// ViewMode represents the current display mode
type ViewMode int

const (
	ViewNamespaces ViewMode = iota
	ViewPods
	ViewNodes
	ViewDeployments
	ViewGPUs
)

// SortMode represents the current sort mode
type SortMode int

const (
	SortByName SortMode = iota
	SortByStatus
	SortByCPU
	SortByMemory
)

// ResourceMetrics holds the resource values and capacity for progress bars.
type ResourceMetrics struct {
	CPURequest  float64
	CPULimit    float64
	CPUUsage    float64
	CPUCapacity float64
	MemRequest  float64
	MemLimit    float64
	MemUsage    float64
	MemCapacity float64

	// NoUsage marks rows whose usage is unknown, so that it is left out of
	// averages and bars rather than counted as zero.
	NoUsage bool
}

// TUIState holds the state of the TUI.
type TUIState struct {
	// lister serves nodes, pods and namespaces (informer cache or API).
	lister clusterLister
	// metrics serves node and pod metrics, refetched at most every 10s.
	metrics *metricsCache

	mode                   ViewMode
	selectedNamespace      string
	selectedNamespaceIndex int // For up/down navigation in namespace view
	refreshInterval        time.Duration
	lastUpdate             time.Time
	showBars               bool
	showPercentages        bool
	compactMode            bool
	showRawResources       bool   // Toggle between ratio format and raw resource values
	showGPU                bool   // Toggle GPU resource columns
	showEfficiency         bool   // Show usage vs requests in the namespace, pod and deployment views
	showCloudInfo          bool   // Toggle cloud provider information display
	showNodeVersion        bool   // Toggle node version display
	showNodeAge            bool   // Toggle node age display
	showNodeGroup          bool   // Toggle node group/pool display
	filterNodeGroup        string // Filter by node group/pool (empty = all)
	filterCapacityType     string // Filter by capacity type: on-demand, spot, fargate (empty = all)
	// Scaling options
	nodeLimit     int
	podLimit      int
	maxConcurrent int
	sortMode      SortMode
	totalNodes    int // Track total for "showing X of Y" display
	totalPods     int
	// Namespace list for navigation
	namespaceList []string
	// Cloud info caching
	cloudCache *cloud.Cache
	// Derived context/cloud metadata for summary header
	contextName   string
	cloudProvider string
	cloudCluster  string
	// termWidth and termHeight are the terminal size the screen was last
	// drawn at; the settings panel scrolls by them.
	termWidth, termHeight int
	// Settings modal state
	showSettingsModal  bool
	modalSelectedRow   int
	modalScrollOffset  int
	modalDirty         bool
	showConfirmDiscard bool
	// Pending settings (staged changes before save)
	pendingShowBars         bool
	pendingShowPercentages  bool
	pendingCompactMode      bool
	pendingShowRawResources bool
	pendingShowCloudInfo    bool
	pendingShowNodeVersion  bool
	pendingShowNodeAge      bool
	pendingShowNodeGroup    bool
	pendingShowGPU          bool
	pendingFilterNodeGroup  string
	pendingFilterCapacity   string
	pendingSortMode         SortMode
	pendingNodeLimit        int
	pendingPodLimit         int
}

// tuiAction tells the event loop what to draw after a key press or resize.
type tuiAction int

const (
	// actionRefresh refetches the current view and redraws the whole screen.
	actionRefresh tuiAction = iota
	// actionRedrawSettings redraws only the settings panel, without fetching.
	actionRedrawSettings
	// actionQuit exits the TUI.
	actionQuit
)

func getSortModeString(mode SortMode) string {
	switch mode {
	case SortByStatus:
		return sortByStatus
	case SortByName:
		return sortByName
	case SortByCPU:
		return sortByCPU
	case SortByMemory:
		return sortByMemory
	default:
		return sortByStatus
	}
}

func getModeString(mode ViewMode) string {
	switch mode {
	case ViewNamespaces:
		return "NAMESPACES"
	case ViewPods:
		return "PODS"
	case ViewNodes:
		return "NODES"
	case ViewDeployments:
		return "DEPLOYMENTS"
	case ViewGPUs:
		return "GPUS"
	default:
		return "UNKNOWN"
	}
}
