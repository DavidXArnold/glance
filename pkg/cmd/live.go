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
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	ui "github.com/gizak/termui/v3"
	"github.com/gizak/termui/v3/widgets"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gitlab.com/davidxarnold/glance/pkg/cloud"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	glanceutil "gitlab.com/davidxarnold/glance/pkg/util"
	"gopkg.in/inf.v0"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	metricsV1beta1api "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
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

const (
	checkboxChecked   = "[✓]"
	checkboxUnchecked = "[ ]"
	defaultNamespace  = "default"

	// Status icons
	statusReady    = "✓"
	statusNotReady = "⊘"
	statusRunning  = "●"
	statusPending  = "○"
	statusFailed   = "✗"

	// Status text labels
	nodeStatusReady    = "Ready"
	nodeStatusNotReady = "NotReady"

	// Sort mode string constant
	sortByStatus = "status"

	// Progress bar thresholds
	thresholdLow      = 50.0
	thresholdMedium   = 75.0
	thresholdHigh     = 90.0
	thresholdCritical = 100.0

	// Default limits for large cluster support
	defaultNodeLimit      = 20
	defaultPodLimit       = 100
	defaultMaxConcurrent  = 50
	largeClusterThreshold = 100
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

// LiveState holds the state for the live TUI
type LiveState struct {
	// lister serves nodes, pods and namespaces (informer cache or API).
	lister clusterLister
	// metrics serves node and pod metrics, refetched at most every 10s.
	metrics *metricsCache

	mode                   ViewMode
	selectedNamespace      string
	selectedNamespaceIndex int // For up/down navigation in namespace view
	refreshInterval        time.Duration
	lastUpdate             time.Time
	table                  *widgets.Table
	statusBar              *widgets.Paragraph
	menuBar                *widgets.Paragraph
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
	// Settings modal state
	showSettingsModal  bool
	settingsModal      *widgets.Table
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

// NewLiveCmd creates the live subcommand
func NewLiveCmd(gc *GlanceConfig) *cobra.Command {
	var refreshInterval int
	var nodeLimit int
	var podLimit int
	var maxConcurrent int
	var sortBy string
	var watchCache bool

	cmd := &cobra.Command{
		Use:   "live",
		Short: "Display live resource monitoring with interactive TUI",
		Long: `Display a live, continuously updating terminal UI showing Kubernetes resource allocation and usage.

View modes:
  - Nodes (default): Shows node capacity, allocation, and usage
  - Namespaces: Shows resource requests, limits, and usage per namespace (navigate with ↑↓, Enter to view)
  - Pods: Shows resource requests, limits, and usage per pod (namespace-scoped)
  - Deployments: Shows deployment resource requests and replica status
  - GPUs ([G]): Shows GPU pools, GPU nodes, pending GPU pods, and wasted-GPU findings

Efficiency ([e]):
  - In the Namespaces, Pods and Deployments views, compares usage with requests
    and flags over- and under-provisioned workloads

Scaling options:
  - Nodes, pods and namespaces are watched rather than re-listed on every refresh
    (--watch-cache, default on); metrics are fetched at most every 10 seconds
  - Use --node-limit to limit displayed nodes (default: 20)
  - Use --pod-limit to limit displayed pods (default: 100)
  - Use --sort-by to sort by status, cpu, memory, or name (default: status)

Namespace navigation:
  - In Namespaces view: Press ↑↓ to select, Enter to view pods in that namespace
  - In Pods/Deployments views: Press ←→ to cycle through namespaces
  - Use -n/--namespace to set the initial namespace (default: the kubeconfig context's namespace)

Controls will be displayed at the bottom of the screen.`,
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Resolve REST config here to ensure flags are respected
			rc, err := gc.configFlags.ToRESTConfig()
			if err != nil {
				return fmt.Errorf("failed to get kubernetes config: %w", err)
			}
			gc.restConfig = rc

			k8sClient, err := kubernetes.NewForConfig(gc.restConfig)
			if err != nil {
				return fmt.Errorf("failed to create kubernetes client: %w", err)
			}

			// Parse sort mode
			sortMode := SortByStatus
			switch sortBy {
			case "name":
				sortMode = SortByName
			case "cpu":
				sortMode = SortByCPU
			case "memory", "mem":
				sortMode = SortByMemory
			case sortByStatus:
				sortMode = SortByStatus
			}

			// Determine initial namespace from flags or context
			namespace, _, err := gc.configFlags.ToRawKubeConfigLoader().Namespace()
			if err != nil {
				log.Debugf("Failed to determine namespace: %v", err)
				namespace = ""
			}
			// Respect the kubeconfig context's namespace (or -n), like kubectl;
			// press ←→ in live mode to cycle namespaces, or "n" for the
			// namespaces view.

			return runLive(cmd.Context(), k8sClient, gc, time.Duration(refreshInterval)*time.Second,
				nodeLimit, podLimit, maxConcurrent, sortMode, namespace, watchCache)
		},
	}

	cmd.Flags().IntVarP(&refreshInterval, "refresh", "r", 2, "Refresh interval in seconds")
	cmd.Flags().IntVar(&nodeLimit, "node-limit", defaultNodeLimit,
		"Maximum nodes to display (0 for unlimited)")
	cmd.Flags().IntVar(&podLimit, "pod-limit", defaultPodLimit,
		"Maximum pods to display per view (0 for unlimited)")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", defaultMaxConcurrent,
		"Maximum parallel workers building table rows")
	cmd.Flags().StringVar(&sortBy, "sort-by", sortByStatus,
		"Sort by: status, name, cpu, memory")
	cmd.Flags().BoolVar(&watchCache, "watch-cache", true,
		"Watch nodes, pods and namespaces instead of re-listing them on every refresh "+
			"(needs list and watch permission; falls back to listing when unavailable)")

	return cmd
}

func runLive(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	gc *GlanceConfig,
	refreshInterval time.Duration,
	nodeLimit, podLimit, maxConcurrent int,
	sortMode SortMode,
	initialNamespace string,
	useWatchCache bool,
) error {
	// Ensure configuration is initialized so that live view honors
	// settings from ~/.glance/config (e.g., show-node-version, show-node-age,
	// show-node-group) even if cobra.OnInitialize did not run for some
	// reason in this execution path.
	if configPath == "" {
		initConfig()
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	metricsClient, err := metricsclientset.NewForConfig(gc.restConfig)
	if err != nil {
		return fmt.Errorf("failed to create metrics client: %w", err)
	}

	// Sync the cache before the TUI takes over the terminal, so progress and
	// fallback messages are readable.
	var lister clusterLister = apiLister{client: k8sClient}
	if useWatchCache {
		wc, cacheErr := startWatchCache(ctx, gc)
		if cacheErr != nil {
			fmt.Fprintf(os.Stderr, "Warning: %v; listing on every refresh instead\n", cacheErr)
		} else {
			defer wc.Stop()
			lister = wc
		}
	}

	// client-go logs through klog to stderr (for example when a watch drops
	// and reconnects); send it to glance's log instead of over the TUI.
	klog.LogToStderr(false)
	klogWriter := log.StandardLogger().WriterLevel(log.DebugLevel)
	defer func() { _ = klogWriter.Close() }()
	klog.SetOutput(klogWriter)

	if err = ui.Init(); err != nil {
		return fmt.Errorf("failed to initialize termui: %w", err)
	}
	defer ui.Close()

	state := &LiveState{
		lister:                 lister,
		metrics:                newMetricsCache(metricsClient, defaultMetricsMinInterval),
		mode:                   ViewNodes,
		selectedNamespace:      initialNamespace,
		selectedNamespaceIndex: 0,
		refreshInterval:        refreshInterval,
		lastUpdate:             time.Now(),
		showBars:               true,
		showPercentages:        true,
		compactMode:            false,
		nodeLimit:              nodeLimit,
		podLimit:               podLimit,
		maxConcurrent:          maxConcurrent,
		sortMode:               sortMode,
		cloudCache:             cloud.NewCache(viper.GetDuration("cloud-cache-ttl"), viper.GetBool("cloud-cache-disk")),
		showGPU:                viper.GetBool("show-gpu"),
		showCloudInfo:          viper.GetBool("show-cloud-provider"),
		showNodeVersion:        viper.GetBool("show-node-version"),
		showNodeAge:            viper.GetBool("show-node-age"),
		showNodeGroup:          viper.GetBool("show-node-group"),
		filterNodeGroup:        viper.GetString("filter-node-group"),
		filterCapacityType:     viper.GetString("filter-capacity-type"),
		showSettingsModal:      false,
		modalSelectedRow:       0,
		modalScrollOffset:      0,
		modalDirty:             false,
		showConfirmDiscard:     false,
	}

	// Check cluster size and warn for large clusters
	// Also detect if cloud provider is present
	nodes, err := state.lister.ListNodes(ctx, nil, nil)
	hasCloudProvider := false
	if err == nil {
		state.totalNodes = len(nodes)
		if state.totalNodes > largeClusterThreshold {
			log.Warnf("Large cluster detected (%d nodes). Showing at most %d nodes (--node-limit); "+
				"raise it with --node-limit or in the settings panel ([?]).",
				state.totalNodes, nodeLimit)
		}
		// Check if any node has a cloud provider ID
		for i := range nodes {
			if providerID := nodes[i].Spec.ProviderID; providerID != "" {
				cp, _ := glanceutil.ParseProviderID(providerID)
				if cp == providerAWS || cp == providerGCE {
					hasCloudProvider = true
					state.cloudProvider = strings.ToUpper(cp)
					break
				}
			}
		}
	}

	// Derive context/cluster names from kubeconfig for summary display.
	state.contextName, state.cloudCluster = getContextAndCluster(gc)

	// If no explicit cloud-provider flag and no cloud provider detected, disable cloud info
	if !viper.IsSet("show-cloud-provider") && !hasCloudProvider {
		state.showCloudInfo = false
	}

	// Initialize UI components
	state.table = widgets.NewTable()
	state.statusBar = widgets.NewParagraph()
	state.menuBar = widgets.NewParagraph()

	state.menuBar.Border = false
	state.menuBar.Text = " Views: [o]Nodes [n]Namespaces [p]Pods [d]Deployments [G]GPUs | " +
		"Toggle: [e]Efficiency [b]Bars [%]Percent [r]Raw [u]GPU [w]Cloud [v]Version [a]Age [g]Group\n" +
		" Sort: [1]Status [2]Name [3]CPU [4]Memory | [?]Settings [q]Quit"
	state.menuBar.TextStyle = ui.NewStyle(ui.ColorYellow)

	// Initial render
	if err := updateDisplay(ctx, k8sClient, state); err != nil {
		return err
	}

	// Set up event handling
	uiEvents := ui.PollEvents()
	ticker := time.NewTicker(refreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil

		case e := <-uiEvents:
			if handleUIEvent(ctx, e, k8sClient, state) {
				return nil
			}

		case <-ticker.C:
			state.lastUpdate = time.Now()
			if err := updateDisplay(ctx, k8sClient, state); err != nil {
				log.Errorf("Failed to update display: %v", err)
			}
		}
	}
}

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
		viper.Set("sort-by", "name")
		writeConfigSafe()
	case "3":
		state.sortMode = SortByCPU
		viper.Set("sort-by", "cpu")
		writeConfigSafe()
	case "4":
		state.sortMode = SortByMemory
		viper.Set("sort-by", "memory")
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

// fetchViewData fetches the header, rows, and per-row metrics for the current view.
func fetchViewData(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	state *LiveState,
) (header []string, data [][]string, metrics []ResourceMetrics, err error) {
	if state.efficiencyActive() {
		header, data, err = fetchEfficiencyData(ctx, state)
		return header, data, nil, err
	}
	switch state.mode {
	case ViewNamespaces:
		return fetchNamespaceData(ctx, state)
	case ViewPods:
		return fetchPodData(ctx, state.selectedNamespace, state)
	case ViewNodes:
		return fetchNodeData(ctx, state)
	case ViewDeployments:
		return fetchDeploymentData(ctx, k8sClient, state.selectedNamespace, state.showRawResources)
	case ViewGPUs:
		header, data, err = fetchGPUData(ctx, state.lister)
		return header, data, nil, err
	}
	return nil, nil, nil, nil
}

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

// updateModalDisplay updates only the modal without fetching data from Kubernetes.
// This is much faster than updateDisplay and should be used when the modal is open.
func updateModalDisplay(state *LiveState) {
	if !state.showSettingsModal {
		return
	}

	termWidth, termHeight := ui.TerminalDimensions()

	// Recreate modal with updated state
	state.settingsModal = createSettingsModal(state, termWidth, termHeight)
	ui.Render(state.settingsModal)

	// Render confirmation dialog if needed
	if state.showConfirmDiscard {
		confirmDialog := createConfirmDialog(termWidth, termHeight)
		ui.Render(confirmDialog)
	}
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

// nsRowData holds data for a single namespace row for parallel processing.
type nsRowData struct {
	row      []string
	metrics  ResourceMetrics
	cpuUsage float64
}

func fetchNamespaceData(
	ctx context.Context,
	state *LiveState,
) ([]string, [][]string, []ResourceMetrics, error) {
	header := []string{
		headerNamespace,
		headerCPURequests,
		headerCPUUsage,
		headerMemoryRequests,
		headerMemoryUsage,
		headerPods,
	}
	if state.showGPU {
		header = append(header, "GPU REQ/LIMIT")
	}

	namespaces, err := state.lister.ListNamespaces(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list namespaces: %w", err)
	}
	allPods, err := state.lister.ListPods(ctx, metav1.NamespaceAll, nil, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to fetch pods: %w", err)
	}
	// Metrics are best-effort: without them usage shows as n/a.
	allPodMetrics, err := state.metrics.PodMetrics(ctx, metav1.NamespaceAll)
	if err != nil {
		log.Debugf("Failed to fetch pod metrics: %v", err)
		allPodMetrics = nil // the client may return an empty list with the error
	}

	// Group pods by namespace
	podsByNS := make(map[string][]*v1.Pod)
	for _, pod := range allPods {
		podsByNS[pod.Namespace] = append(podsByNS[pod.Namespace], pod)
	}

	// Group metrics by namespace+pod
	metricsByPod := make(map[string]*metricsV1beta1api.PodMetrics)
	if allPodMetrics != nil {
		for i := range allPodMetrics.Items {
			pm := &allPodMetrics.Items[i]
			key := pm.Namespace + "/" + pm.Name
			metricsByPod[key] = pm
		}
	}

	// Process namespaces in parallel
	nsData := make([]nsRowData, len(namespaces))
	var wg sync.WaitGroup
	sem := make(chan struct{}, state.maxConcurrent)

	for i, ns := range namespaces {
		wg.Add(1)
		go func(idx int, ns string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			nsData[idx] = processNamespacePods(
				ns, podsByNS[ns], metricsByPod, state,
			)
		}(i, ns)
	}
	wg.Wait()

	// Sort based on sort mode
	switch state.sortMode {
	case SortByName:
		sort.Slice(nsData, func(i, j int) bool {
			return nsData[i].row[0] < nsData[j].row[0]
		})
	case SortByCPU:
		sort.Slice(nsData, func(i, j int) bool {
			return nsData[i].cpuUsage > nsData[j].cpuUsage
		})
	default:
		// Default: sort by name
		sort.Slice(nsData, func(i, j int) bool {
			return nsData[i].row[0] < nsData[j].row[0]
		})
	}

	// Build final rows and metrics
	rows := make([][]string, 0, len(nsData))
	metrics := make([]ResourceMetrics, 0, len(nsData))
	namespaceList := make([]string, 0, len(nsData))
	for _, nd := range nsData {
		rows = append(rows, nd.row)
		if allPodMetrics == nil {
			// Not even empty namespaces can be summarized without metrics.
			nd.metrics.NoUsage = true
		}
		metrics = append(metrics, nd.metrics)
		namespaceList = append(namespaceList, nd.row[0])
	}

	// Store namespace list for navigation
	state.namespaceList = namespaceList

	// Ensure selected index is within bounds
	if state.selectedNamespaceIndex >= len(namespaceList) {
		state.selectedNamespaceIndex = 0
	}

	return header, rows, metrics, nil
}

// processNamespacePods aggregates resource usage for all pods in a single namespace.
func processNamespacePods(
	nsName string,
	pods []*v1.Pod,
	metricsByPod map[string]*metricsV1beta1api.PodMetrics,
	state *LiveState,
) nsRowData {
	cpuReq := resource.NewMilliQuantity(0, resource.DecimalSI)
	cpuLimit := resource.NewMilliQuantity(0, resource.DecimalSI)
	memReq := resource.NewQuantity(0, resource.BinarySI)
	memLimit := resource.NewQuantity(0, resource.BinarySI)
	cpuUsage := resource.NewMilliQuantity(0, resource.DecimalSI)
	memUsage := resource.NewQuantity(0, resource.BinarySI)
	gpuReq := resource.NewQuantity(0, resource.DecimalSI)
	gpuLimit := resource.NewQuantity(0, resource.DecimalSI)

	// Usage is unknown only if pods should be using something and none of
	// them has metrics.
	measured, unmeasured := 0, 0
	for _, pod := range pods {
		// Effective requests/limits as the scheduler computes them (init
		// containers, sidecars, overhead and pod-level resources included).
		r := effectivePodResources(pod)
		cpuReq.Add(r.cpuReq)
		cpuLimit.Add(r.cpuLimit)
		memReq.Add(r.memReq)
		memLimit.Add(r.memLimit)
		gpuReq.Add(r.gpuReq)
		gpuLimit.Add(r.gpuLimit)

		key := pod.Namespace + "/" + pod.Name
		if pm, ok := metricsByPod[key]; ok {
			measured++
			for _, container := range pm.Containers {
				cpuUsage.Add(container.Usage[v1.ResourceCPU])
				memUsage.Add(container.Usage[v1.ResourceMemory])
			}
		} else if !podFinished(pod) {
			unmeasured++
		}
	}
	noUsage := measured == 0 && unmeasured > 0

	cpuUsagePct := float64(0)
	if cpuLimit.MilliValue() > 0 {
		cpuUsagePct = float64(cpuUsage.MilliValue()) / float64(cpuLimit.MilliValue()) * 100
	}

	row := []string{
		nsName,
		formatResourceRatio(cpuReq, cpuLimit, false, state.showRawResources),
		formatUsageRatio(cpuUsage, cpuLimit, false, state.showRawResources, noUsage),
		formatResourceRatio(memReq, memLimit, true, state.showRawResources),
		formatUsageRatio(memUsage, memLimit, true, state.showRawResources, noUsage),
		fmt.Sprintf("%d", len(pods)),
	}
	if state.showGPU {
		if gpuReq.Value() > 0 || gpuLimit.Value() > 0 {
			row = append(row, fmt.Sprintf("%d / %d", gpuReq.Value(), gpuLimit.Value()))
		} else {
			row = append(row, "—")
		}
	}

	metrics := ResourceMetrics{
		CPURequest:  float64(cpuReq.MilliValue()) / 1000.0,
		CPULimit:    float64(cpuLimit.MilliValue()) / 1000.0,
		CPUUsage:    float64(cpuUsage.MilliValue()) / 1000.0,
		CPUCapacity: float64(cpuLimit.MilliValue()) / 1000.0,
		MemRequest:  float64(memReq.Value()),
		MemLimit:    float64(memLimit.Value()),
		MemUsage:    float64(memUsage.Value()),
		MemCapacity: float64(memLimit.Value()),
		NoUsage:     noUsage,
	}

	return nsRowData{
		row:      row,
		metrics:  metrics,
		cpuUsage: cpuUsagePct,
	}
}

// podRowData holds data for a single pod row for sorting and limiting.
type podRowData struct {
	summary   *PodSummaryRow
	isRunning bool
	cpuUsage  float64
	memUsage  float64
}

func fetchPodData(
	ctx context.Context,
	namespace string,
	state *LiveState,
) ([]string, [][]string, []ResourceMetrics, error) {
	header := []string{
		headerPod,
		headerCPURequests,
		headerCPUUsage,
		headerMemoryRequests,
		headerMemoryUsage,
		headerStatus,
	}
	if state.showGPU {
		// Insert GPU column before STATUS
		header = append(header[:len(header)-1], "GPU REQ/LIMIT", header[len(header)-1])
	}

	pods, err := state.lister.ListPods(ctx, namespace, nil, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list pods: %w", err)
	}
	// Metrics are best-effort; without them usage shows as n/a.
	podMetrics, err := state.metrics.PodMetrics(ctx, namespace)
	if err != nil {
		log.Debugf("Failed to fetch pod metrics for namespace %q: %v", namespace, err)
	}

	// Shared row builder so that static and live views stay in sync.
	podSummaries := podSummaryRows(pods, podMetrics)

	state.totalPods = len(podSummaries)

	// Sort on cheap keys first, then format only the rows that are shown:
	// formatting every pod dominated this view's cost on large clusters.
	podData := make([]podRowData, len(podSummaries))
	for i := range podSummaries {
		ps := &podSummaries[i]
		podData[i] = podRowData{
			summary:   ps,
			isRunning: ps.Status == string(v1.PodRunning),
			cpuUsage:  usagePercent(ps.CPUUsage.MilliValue(), ps.CPULimit.MilliValue()),
			memUsage:  usagePercent(ps.MemUsage.Value(), ps.MemLimit.Value()),
		}
	}

	// Status sort puts non-running pods (Pending, Failed, etc.) first.
	sortRowsByMode(podData, state.sortMode, func(p *podRowData) rowSortKey {
		return rowSortKey{healthy: p.isRunning, name: p.summary.Name, cpu: p.cpuUsage, mem: p.memUsage}
	})

	// Apply pod limit
	limit := len(podData)
	if state.podLimit > 0 && state.podLimit < limit {
		limit = state.podLimit
	}

	rows := make([][]string, 0, limit)
	metrics := make([]ResourceMetrics, 0, limit)
	for i := 0; i < limit; i++ {
		row, m := formatPodRow(podData[i].summary, state)
		rows = append(rows, row)
		metrics = append(metrics, m)
	}

	return header, rows, metrics, nil
}

// nodeRowData holds data for a single node row for parallel processing.
type nodeRowData struct {
	row            []string
	metrics        ResourceMetrics
	isReady        bool
	cpuUsage       float64
	memUsage       float64
	creationTime   time.Time
	nodeVersion    string
	providerID     string
	region         string
	instanceType   string
	nodeGroup      string
	fargateProfile string
	capacityType   string
}

// buildNodeHeader constructs the table header based on toggle states.
func buildNodeHeader(state *LiveState) []string {
	header := []string{headerNode, headerStatus}

	if state.showNodeVersion {
		header = append(header, "VERSION")
	}
	if state.showNodeAge {
		header = append(header, "AGE")
	}
	if state.showNodeGroup {
		header = append(header, "NODE GROUP/POOL")
	}

	header = append(header,
		"CPU ALLOCATED/CAPACITY",
		"CPU USAGE/CAPACITY",
		"MEMORY ALLOCATED/CAPACITY",
		"MEMORY USAGE/CAPACITY",
		headerPods,
	)

	if state.showGPU {
		header = append(header, "GPU REQ/ALLOC", headerGPUModel)
	}

	if state.showCloudInfo {
		header = append(header, "PROVIDER", "REGION", "INSTANCE TYPE", "CAPACITY")
	}

	return header
}

// processNodeRow builds a single node row with metrics using aggregated
// NodeStats produced by core.ComputeNodeSnapshot.
func processNodeRow(
	node v1.Node,
	stats *NodeStats,
	state *LiveState,
) ([]string, ResourceMetrics, nodeRowData) {
	// Get node status from conditions (for icons) but rely on aggregated
	// NodeStats for resource values.
	isReady := false
	nodeStatus := "Unknown"
	for _, condition := range node.Status.Conditions {
		if condition.Type == v1.NodeReady {
			if condition.Status == v1.ConditionTrue {
				nodeStatus = statusReady + " " + nodeStatusReady
				isReady = true
			} else {
				nodeStatus = statusNotReady + " " + nodeStatusNotReady
			}
			break
		}
	}

	cpuCap := node.Status.Capacity.Cpu()
	memCap := node.Status.Capacity.Memory()

	// Allocated resources and usage come from aggregated NodeStats.
	cpuAlloc := stats.AllocatedCPUrequests
	memAlloc := stats.AllocatedMemoryRequests

	var cpuUsage resource.Quantity
	if stats.UsageCPU != nil {
		cpuUsage = *stats.UsageCPU
	} else {
		cpuUsage = *resource.NewMilliQuantity(0, resource.DecimalSI)
	}

	var memUsage resource.Quantity
	if stats.UsageMemory != nil {
		memUsage = *stats.UsageMemory
	} else {
		memUsage = *resource.NewQuantity(0, resource.BinarySI)
	}

	noUsage := stats.UsageCPU == nil || stats.UsageMemory == nil

	podCount := stats.PodCount

	cpuUsagePct := float64(0)
	if cpuCap.MilliValue() > 0 {
		cpuUsagePct = float64(cpuUsage.MilliValue()) / float64(cpuCap.MilliValue()) * 100
	}
	memUsagePct := float64(0)
	if memCap.Value() > 0 {
		memUsagePct = float64(memUsage.Value()) / float64(memCap.Value()) * 100
	}

	// Build row with all columns
	row := []string{node.Name, nodeStatus}

	// Add optional columns based on toggles
	if state.showNodeVersion {
		row = append(row, node.Status.NodeInfo.KubeletVersion)
	}
	if state.showNodeAge {
		row = append(row, glanceutil.FormatAge(node.CreationTimestamp.Time))
	}

	// Extract node group/pool from labels
	nodeGroup := extractNodeGroupFromLabels(node.Labels)

	if state.showNodeGroup {
		row = append(row, nodeGroup)
	}

	// Add resource columns
	row = append(row,
		formatResourceRatio(&cpuAlloc, cpuCap, false, state.showRawResources),
		formatUsageRatio(&cpuUsage, cpuCap, false, state.showRawResources, stats.UsageCPU == nil),
		formatResourceRatio(&memAlloc, memCap, true, state.showRawResources),
		formatUsageRatio(&memUsage, memCap, true, state.showRawResources, stats.UsageMemory == nil),
		fmt.Sprintf("%d", podCount),
	)

	// GPU columns (only when toggled on)
	if state.showGPU {
		gpu := formatAcceleratorRatios(stats.Accelerators, ", ")
		if gpu == "" {
			gpu = "—"
		}
		row = append(row, gpu, formatGPUModel(stats))
	}

	metrics := ResourceMetrics{
		CPURequest:  float64(cpuAlloc.MilliValue()) / 1000.0,
		CPULimit:    float64(cpuCap.MilliValue()) / 1000.0,
		CPUUsage:    float64(cpuUsage.MilliValue()) / 1000.0,
		CPUCapacity: float64(cpuCap.MilliValue()) / 1000.0,
		MemRequest:  float64(memAlloc.Value()),
		MemLimit:    float64(memCap.Value()),
		MemUsage:    float64(memUsage.Value()),
		MemCapacity: float64(memCap.Value()),
		NoUsage:     noUsage,
	}

	rowData := nodeRowData{
		row:          row,
		metrics:      metrics,
		isReady:      isReady,
		cpuUsage:     cpuUsagePct,
		memUsage:     memUsagePct,
		creationTime: node.CreationTimestamp.Time,
		nodeVersion:  node.Status.NodeInfo.KubeletVersion,
		providerID:   node.Spec.ProviderID,
		nodeGroup:    nodeGroup,
	}

	// Get region from labels
	if region, ok := node.Labels["topology.kubernetes.io/region"]; ok {
		rowData.region = region
	}

	// Extract capacity type from labels
	capacityType := extractCapacityTypeFromLabels(node.Labels)
	rowData.capacityType = capacityType

	// Extract Fargate profile if present
	if profile, ok := node.Labels["eks.amazonaws.com/fargate-profile"]; ok {
		rowData.fargateProfile = profile
		rowData.capacityType = "FARGATE"
	}

	return row, metrics, rowData
}

// extractNodeGroupFromLabels extracts node group/pool name from node labels.
func extractNodeGroupFromLabels(labels map[string]string) string {
	// EKS node group
	if ng, ok := labels["eks.amazonaws.com/nodegroup"]; ok {
		return ng
	}
	// GKE node pool
	if np, ok := labels["cloud.google.com/gke-nodepool"]; ok {
		return np
	}
	// AKS node pool
	if np, ok := labels["agentpool"]; ok {
		return np
	}
	// Kops instance group
	if ig, ok := labels["kops.k8s.io/instancegroup"]; ok {
		return ig
	}
	return ""
}

// extractCapacityTypeFromLabels extracts capacity type from node labels.
// Returns empty string if no capacity type label is found (not a cloud provider).
func extractCapacityTypeFromLabels(labels map[string]string) string {
	// EKS capacity type
	if ct, ok := labels["eks.amazonaws.com/capacityType"]; ok {
		return strings.ToUpper(ct)
	}
	// karpenter capacity type
	if ct, ok := labels["karpenter.sh/capacity-type"]; ok {
		return strings.ToUpper(ct)
	}
	// GKE spot
	if spot, ok := labels["cloud.google.com/gke-spot"]; ok {
		if spot == "true" {
			return "SPOT"
		}
		return "ON_DEMAND"
	}
	// GKE preemptible (legacy)
	if pre, ok := labels["cloud.google.com/gke-preemptible"]; ok {
		if pre == "true" {
			return "SPOT"
		}
		return "ON_DEMAND"
	}
	// Return empty if no cloud provider capacity labels found
	return ""
}

// fetchCloudInfoForNodes fetches cloud provider info for all nodes with caching.
func fetchCloudInfoForNodes(ctx context.Context, nodeData []nodeRowData, state *LiveState) {
	if !viper.GetBool("show-cloud-provider") || !state.showCloudInfo {
		return
	}

	var wg sync.WaitGroup
	var mu sync.Mutex

	for i := range nodeData {
		if nodeData[i].providerID == "" {
			continue
		}

		cp, id := glanceutil.ParseProviderID(nodeData[i].providerID)
		if len(id) == 0 {
			log.Debugf("invalid provider ID format: %s", nodeData[i].providerID)
			continue
		}

		// Normalize instance identifier for providers that expect a specific form.
		// AWS: aws:///zone/i-instanceid -> id = ["", "zone", "i-instanceid"]
		// GCE: gce://project/zone/instance -> id = ["project", "zone", "instance"]
		var instanceKey string
		switch cp {
		case cloud.ProviderAWS:
			if len(id) < 3 {
				log.Debugf("invalid AWS provider ID format: %s", nodeData[i].providerID)
				continue
			}
			instanceKey = id[2]
		case cloud.ProviderGCE:
			instanceKey = strings.Join(id, "/")
		default:
			log.Debugf("unsupported cloud provider: %s", cp)
			continue
		}

		providerName := cp
		cacheKey := nodeData[i].providerID

		wg.Add(1)
		go func(idx int, providerName, instanceKey, cacheKey string) {
			defer wg.Done()

			// First, try the cache (GetOrFetch handles both cache and provider).
			md, err := state.cloudCache.GetOrFetch(ctx, providerName, instanceKey)
			if err != nil {
				log.WithFields(log.Fields{
					logFieldNode:        nodeData[idx].row[0],
					logFieldProvider:    providerName,
					logFieldProviderID:  cacheKey,
					logFieldInstanceKey: instanceKey,
				}).Warnf("failed to fetch cloud metadata: %v", err)
				return
			}
			if md == nil {
				log.WithFields(log.Fields{
					logFieldNode:        nodeData[idx].row[0],
					logFieldProvider:    providerName,
					logFieldProviderID:  cacheKey,
					logFieldInstanceKey: instanceKey,
				}).Debug("no cloud metadata returned for node")
				return
			}

			// Cache under the full providerID as well to avoid recomputing keys.
			state.cloudCache.Set(cacheKey, md)

			mu.Lock()
			defer mu.Unlock()
			node := &nodeData[idx]
			node.instanceType = md.InstanceType
			if md.NodeGroup != "" {
				node.nodeGroup = md.NodeGroup
			}
			if md.FargateProfile != "" {
				node.fargateProfile = md.FargateProfile
			}
			if md.CapacityType != "" {
				node.capacityType = md.CapacityType
			}
		}(i, providerName, instanceKey, cacheKey)
	}
	wg.Wait()

	// Add cloud columns to rows if cloud info is enabled
	if state.showCloudInfo {
		for i := range nodeData {
			provider := ""
			if nodeData[i].providerID != "" {
				cp, _ := glanceutil.ParseProviderID(nodeData[i].providerID)
				provider = strings.ToUpper(cp)
			}
			nodeData[i].row = append(nodeData[i].row,
				provider, nodeData[i].region, nodeData[i].instanceType, nodeData[i].capacityType)
		}
	}
}

func fetchNodeData(
	ctx context.Context,
	state *LiveState,
) ([]string, [][]string, []ResourceMetrics, error) {
	header := buildNodeHeader(state)

	nodes, err := state.lister.ListNodes(ctx, nil, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list nodes: %w", err)
	}
	state.totalNodes = len(nodes)

	allPods, err := state.lister.ListPods(ctx, metav1.NamespaceAll, nil, nonTerminatedPodSelector)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list pods: %w", err)
	}

	// Metrics are best-effort: without metrics-server the view still shows
	// capacity and allocation, with usage empty.
	nodeMetrics, err := state.metrics.NodeMetrics(ctx)
	if err != nil {
		log.Debugf("Failed to fetch node metrics: %v", err)
	}

	// Build metrics map
	metricsMap := make(map[string]*metricsV1beta1api.NodeMetrics)
	if nodeMetrics != nil {
		for i := range nodeMetrics.Items {
			metricsMap[nodeMetrics.Items[i].Name] = &nodeMetrics.Items[i]
		}
	}

	// Group pods by node name (O(n) instead of O(n*m) API calls)
	podsByNode := make(map[string][]*v1.Pod, len(nodes))
	for _, pod := range allPods {
		if nodeName := pod.Spec.NodeName; nodeName != "" {
			podsByNode[nodeName] = append(podsByNode[nodeName], pod)
		}
	}

	// Use shared core aggregation to compute NodeStats first.
	snapshotOpts := core.NodeSnapshotOptions{RequireMetrics: false}
	nm, _, err := core.ComputeNodeSnapshot(nodes, podsByNode, metricsMap, snapshotOpts)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to compute node snapshot: %w", err)
	}

	// Process nodes in parallel with semaphore for concurrency limit
	nodeData := make([]nodeRowData, len(nodes))
	var mu sync.Mutex
	sem := make(chan struct{}, state.maxConcurrent)

	var wg sync.WaitGroup
	for i, node := range nodes {
		wg.Add(1)
		go func(idx int, node v1.Node) {
			defer wg.Done()
			sem <- struct{}{}        // acquire
			defer func() { <-sem }() // release

			stats := nm[node.Name]
			_, _, rowData := processNodeRow(node, stats, state)

			mu.Lock()
			nodeData[idx] = rowData
			mu.Unlock()
		}(i, node)
	}
	wg.Wait()

	// Fetch cloud info asynchronously if enabled
	fetchCloudInfoForNodes(ctx, nodeData, state)

	// Apply filters
	nodeData = filterNodeData(nodeData, state)

	// Sort based on sort mode
	sortNodeData(nodeData, state.sortMode)

	// Update total after filtering
	state.totalNodes = len(nodeData)

	// Apply node limit
	limit := len(nodeData)
	if state.nodeLimit > 0 && state.nodeLimit < limit {
		limit = state.nodeLimit
	}

	// Build final rows and metrics
	rows := make([][]string, 0, limit)
	metrics := make([]ResourceMetrics, 0, limit)
	for i := 0; i < limit; i++ {
		rows = append(rows, nodeData[i].row)
		metrics = append(metrics, nodeData[i].metrics)
	}

	return header, rows, metrics, nil
}

// filterNodeData filters node data based on state filters.
func filterNodeData(data []nodeRowData, state *LiveState) []nodeRowData {
	if state.filterNodeGroup == "" && state.filterCapacityType == "" {
		return data // No filtering needed
	}

	filtered := make([]nodeRowData, 0, len(data))
	for _, row := range data {
		// Filter by node group/pool if specified
		if state.filterNodeGroup != "" {
			if row.nodeGroup == "" || !strings.Contains(strings.ToLower(row.nodeGroup), strings.ToLower(state.filterNodeGroup)) {
				lowerFilter := strings.ToLower(state.filterNodeGroup)
				if row.fargateProfile == "" ||
					!strings.Contains(strings.ToLower(row.fargateProfile), lowerFilter) {
					continue
				}
			}
		}

		// Filter by capacity type if specified
		if state.filterCapacityType != "" {
			if !strings.EqualFold(row.capacityType, state.filterCapacityType) {
				continue
			}
		}

		filtered = append(filtered, row)
	}
	return filtered
}

// sortNodeData sorts node data based on sort mode
func sortNodeData(data []nodeRowData, mode SortMode) {
	// Status sort puts NotReady nodes first.
	sortRowsByMode(data, mode, func(n *nodeRowData) rowSortKey {
		return rowSortKey{healthy: n.isReady, name: n.row[0], cpu: n.cpuUsage, mem: n.memUsage}
	})
}

// rowSortKey holds the fields that the live view sort modes compare.
type rowSortKey struct {
	healthy  bool
	name     string
	cpu, mem float64
}

// sortRowsByMode sorts rows for a sort mode. Status sort puts unhealthy rows
// first, then orders by CPU usage descending; CPU and memory sort descending.
func sortRowsByMode[T any](data []T, mode SortMode, key func(*T) rowSortKey) {
	switch mode {
	case SortByStatus, SortByName, SortByCPU, SortByMemory:
	default:
		return
	}
	less := func(i, j int) bool {
		a, b := key(&data[i]), key(&data[j])
		switch mode {
		case SortByStatus:
			if a.healthy != b.healthy {
				return !a.healthy
			}
			return a.cpu > b.cpu
		case SortByName:
			return a.name < b.name
		case SortByCPU:
			return a.cpu > b.cpu
		case SortByMemory:
			return a.mem > b.mem
		}
		return false
	}
	sort.Slice(data, less)
}

func fetchDeploymentData(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	namespace string,
	showRaw bool,
) ([]string, [][]string, []ResourceMetrics, error) {
	header := []string{
		headerDeployment, headerStatus, headerCPURequests, headerMemoryRequests,
		"REPLICAS", "READY", "AVAILABLE",
	}

	// Use shared aggregation helper so that static and live deployment views stay in sync.
	deploySummaries, err := CollectDeploymentStats(ctx, k8sClient, namespace, nil, nil)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to list deployments: %w", err)
	}

	rows := make([][]string, 0, len(deploySummaries))
	metrics := make([]ResourceMetrics, 0, len(deploySummaries))

	for _, ds := range deploySummaries {
		cpuReq := ds.CPUReq
		cpuLimit := ds.CPULimit
		memReq := ds.MemReq
		memLimit := ds.MemLimit

		rows = append(rows, []string{
			ds.Name,
			ds.Status,
			formatResourceRatio(cpuReq, cpuLimit, false, showRaw),
			formatResourceRatio(memReq, memLimit, true, showRaw),
			fmt.Sprintf("%d", ds.Replicas),
			fmt.Sprintf("%d", ds.Ready),
			fmt.Sprintf("%d", ds.Available),
		})

		metrics = append(metrics, ResourceMetrics{
			CPURequest:  float64(cpuReq.MilliValue()) / 1000.0,
			CPULimit:    float64(cpuLimit.MilliValue()) / 1000.0,
			CPUCapacity: float64(cpuLimit.MilliValue()) / 1000.0,
			MemRequest:  float64(memReq.Value()),
			MemLimit:    float64(memLimit.Value()),
			MemCapacity: float64(memLimit.Value()),
			NoUsage:     true, // Deployments don't have direct usage metrics
		})
	}

	return header, rows, metrics, nil
}

func getSortModeString(mode SortMode) string {
	switch mode {
	case SortByStatus:
		return sortByStatus
	case SortByName:
		return "name"
	case SortByCPU:
		return "cpu"
	case SortByMemory:
		return "memory"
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

// formatResourceRatio formats CPU or memory as "used / total" ratio
// For CPU: "10.2 / 17" (cores)
// For memory: "44.7Gi / 66Gi" (binary units)
func formatResourceRatio(used, total *resource.Quantity, isMemory, showRaw bool) string {
	if showRaw {
		// Raw mode: show Kubernetes resource strings
		usedStr := "0"
		totalStr := "0"
		if used != nil && !used.IsZero() {
			usedStr = used.String()
		}
		if total != nil && !total.IsZero() {
			totalStr = total.String()
		}
		return fmt.Sprintf("%s / %s", usedStr, totalStr)
	}

	// Ratio mode: human-readable format
	if isMemory {
		return fmt.Sprintf("%s / %s", formatBytes(used), formatBytes(total))
	}
	return fmt.Sprintf("%s / %s", formatMilliCPU(used), formatMilliCPU(total))
}

// formatUsageRatio formats usage against total like formatResourceRatio, with
// usage as usageNA when it is unknown because no metrics were reported.
func formatUsageRatio(used, total *resource.Quantity, isMemory, showRaw, noUsage bool) string {
	ratio := formatResourceRatio(used, total, isMemory, showRaw)
	if !noUsage {
		return ratio
	}
	_, limit, _ := strings.Cut(ratio, " / ")
	return usageNA + " / " + limit
}

func formatMilliCPU(q *resource.Quantity) string {
	if q == nil || q.IsZero() {
		return "0"
	}
	cores := float64(q.MilliValue()) / 1000.0
	// For values >= 1 core, show as cores
	if cores >= 1.0 {
		return fmt.Sprintf("%.1f", cores)
	}
	// For values < 1 core, show in millicores with 'm' suffix
	return fmt.Sprintf("%dm", q.MilliValue())
}

func formatBytes(q *resource.Quantity) string {
	if q == nil || q.IsZero() {
		return "0"
	}

	bytes := q.Value()
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
	)

	switch {
	case bytes >= GB:
		return fmt.Sprintf("%.2fGi", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.2fMi", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.2fKi", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%dB", bytes)
	}
}

func multiplyQuantity(q *resource.Quantity, multiplier int) *resource.Quantity {
	if q == nil {
		return resource.NewQuantity(0, resource.BinarySI)
	}
	// Multiply exactly: Value() would round 100m up to one whole core.
	product := new(inf.Dec).Mul(q.AsDec(), inf.NewDec(int64(multiplier), 0))
	return resource.NewDecimalQuantity(*product, q.Format)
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

// getContextAndCluster returns the kubeconfig context and cluster name in use
// for display, honoring --context, --cluster and --kubeconfig.
func getContextAndCluster(gc *GlanceConfig) (contextName, clusterName string) {
	if gc == nil || gc.configFlags == nil {
		return "", ""
	}

	rawConfig, err := gc.configFlags.ToRawKubeConfigLoader().RawConfig()
	if err != nil {
		log.Debugf("Unable to determine kubeconfig context: %v", err)
		return "", ""
	}

	// RawConfig is the file's content, without the flags applied.
	contextName = rawConfig.CurrentContext
	if override := gc.configFlags.Context; override != nil && *override != "" {
		contextName = *override
	}
	if ctx, ok := rawConfig.Contexts[contextName]; ok {
		clusterName = ctx.Cluster
	}
	if override := gc.configFlags.ClusterName; override != nil && *override != "" {
		clusterName = *override
	}

	return contextName, clusterName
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

// initPendingState copies current settings to pending state when modal opens.
func initPendingState(state *LiveState) {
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
func applyPendingState(state *LiveState) {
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

	// Save to viper
	saveAllSettings(state)
	state.modalDirty = false
}

// saveAllSettings saves all settings to viper configuration.
func saveAllSettings(state *LiveState) {
	viper.Set("show-bars", state.showBars)
	viper.Set("show-percentages", state.showPercentages)
	viper.Set("compact-mode", state.compactMode)
	viper.Set("show-raw-resources", state.showRawResources)
	viper.Set("show-cloud-provider", state.showCloudInfo)
	viper.Set("show-node-version", state.showNodeVersion)
	viper.Set("show-node-age", state.showNodeAge)
	viper.Set("show-node-group", state.showNodeGroup)
	viper.Set("show-gpu", state.showGPU)
	viper.Set("filter-node-group", state.filterNodeGroup)
	viper.Set("filter-capacity-type", state.filterCapacityType)
	viper.Set("sort-by", getSortModeString(state.sortMode))
	viper.Set("node-limit", state.nodeLimit)
	viper.Set("pod-limit", state.podLimit)

	writeConfigSafe()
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
func updateModalScroll(state *LiveState, allRows [][]string, visibleRows int) {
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
func buildSettingsRows(state *LiveState) [][]string {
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
		{"", "Node Limit (←/→ adjust)", fmt.Sprintf("%d", state.pendingNodeLimit)},
		{"", "Pod Limit (←/→ adjust)", fmt.Sprintf("%d", state.pendingPodLimit)},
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
func createSettingsModal(state *LiveState, termWidth, termHeight int) *widgets.Table {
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
func handleModalEvent(e ui.Event, state *LiveState) {
	_, termHeight := ui.TerminalDimensions()
	allRows := buildSettingsRows(state)
	totalRows := len(allRows)
	visibleRows := settingsVisibleRows(termHeight, totalRows-1)

	// Find next/previous selectable row
	findNextSelectableRow := func(current, direction int) int {
		for i := current + direction; i >= 0 && i < totalRows; i += direction {
			if isSelectableSettingsRow(allRows[i]) {
				return i
			}
		}
		return current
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

	case "<PageUp>":
		newRow := state.modalSelectedRow - visibleRows
		if newRow < 0 {
			newRow = 0
		}
		state.modalSelectedRow = findNextSelectableRow(newRow, 1)
		updateModalScroll(state, allRows, visibleRows)

	case "<PageDown>":
		newRow := state.modalSelectedRow + visibleRows
		if newRow >= totalRows {
			newRow = totalRows - 1
		}
		state.modalSelectedRow = findNextSelectableRow(newRow, -1)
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
func toggleModalSetting(state *LiveState, row []string) {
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
func adjustModalLimit(state *LiveState, row []string, delta int) {
	if len(row) < 2 {
		return
	}

	switch row[1] {
	case "Node Limit":
		state.pendingNodeLimit += delta
		if state.pendingNodeLimit < 10 {
			state.pendingNodeLimit = 10
		}
		if state.pendingNodeLimit > 1000 {
			state.pendingNodeLimit = 1000
		}
		state.modalDirty = true
	case "Pod Limit":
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
func handleConfirmEvent(e ui.Event, state *LiveState) {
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

// fetchGPUData builds the live GPU view: one row per GPU pool (model and
// accelerator type), one per GPU node, and one per pending GPU pod, followed
// by findings, separated by blank rows.
func fetchGPUData(ctx context.Context, lister clusterLister) ([]string, [][]string, error) {
	header := []string{"NAME", headerGPUModel, "STATE", "GPU REQ/ALLOC", headerFree, "GPU PODS", "OTHER PODS"}

	report, err := collectGPUReport(ctx, lister)
	if err != nil {
		return nil, nil, err
	}
	if len(report.Nodes) == 0 {
		return header, [][]string{{"No GPU nodes found", "", "", "", "", "", ""}}, nil
	}

	blank := make([]string, len(header))
	var data [][]string
	for i := range report.Pools {
		p := &report.Pools[i]
		data = append(data, []string{
			"POOL " + core.ShortAcceleratorName(p.Resource),
			p.Model,
			fmt.Sprintf("largest free %d", p.LargestFreeBlock),
			fmt.Sprintf("%d / %d", p.Requests, p.Allocatable),
			fmt.Sprintf("%d", p.Free),
			"", "",
		})
	}

	data = append(data, blank)
	for i := range report.Nodes {
		n := &report.Nodes[i]
		var free int64
		for _, acc := range n.Accelerators {
			free += acc.Free()
		}
		data = append(data, []string{
			n.Name, n.Model, n.State,
			formatAcceleratorRatios(n.Accelerators, ", "),
			fmt.Sprintf("%d", free),
			fmt.Sprintf("%d", n.GPUPods),
			fmt.Sprintf("%d", n.OtherPods),
		})
	}

	if len(report.Pending) > 0 {
		data = append(data, blank)
		for i := range report.Pending {
			p := &report.Pending[i]
			fits := "pending, fits"
			if !p.Fits {
				fits = "pending, no fit"
			}
			data = append(data, []string{
				p.Namespace + "/" + p.Name, "", fits,
				fmt.Sprintf("%d %s", p.Requested, core.ShortAcceleratorName(p.Resource)),
				fmt.Sprintf("largest %d", p.LargestFreeBlock),
				glanceutil.FormatDuration(p.Age), "",
			})
		}
	}

	if len(report.Findings) > 0 {
		data = append(data, blank)
		for _, f := range report.Findings {
			data = append(data, []string{"! " + gpuFindingTitles[f.Kind], f.Subject, f.Message, "", "", "", ""})
		}
	}
	return header, data, nil
}

// watchCacheSyncTimeout bounds the initial cache sync. Listing every pod in a
// very large cluster can take a while; past this, fall back to listing.
const watchCacheSyncTimeout = 2 * time.Minute

// startWatchCache starts an informer cache for live mode. It uses a client
// without --request-timeout, which would otherwise cut every watch short.
func startWatchCache(ctx context.Context, gc *GlanceConfig) (*WatchCache, error) {
	cfg := rest.CopyConfig(gc.restConfig)
	cfg.Timeout = 0
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create watch client: %w", err)
	}
	fmt.Fprintln(os.Stderr, "Syncing nodes, pods and namespaces...")
	wc := NewWatchCache(client)
	if err := wc.Start(ctx, watchCacheSyncTimeout); err != nil {
		return nil, fmt.Errorf("watch cache unavailable: %w", err)
	}
	return wc, nil
}

// usagePercent returns used as a percentage of limit, or 0 without a limit.
func usagePercent(used, limit int64) float64 {
	if limit <= 0 {
		return 0
	}
	return float64(used) / float64(limit) * 100
}

// formatPodRow formats one pod's row and bar metrics for the live Pods view.
func formatPodRow(ps *PodSummaryRow, state *LiveState) ([]string, ResourceMetrics) {
	raw := state.showRawResources
	row := []string{
		ps.Name,
		formatResourceRatio(ps.CPUReq, ps.CPULimit, false, raw),
		formatUsageRatio(ps.CPUUsage, ps.CPULimit, false, raw, ps.NoUsage),
		formatResourceRatio(ps.MemReq, ps.MemLimit, true, raw),
		formatUsageRatio(ps.MemUsage, ps.MemLimit, true, raw, ps.NoUsage),
	}
	if state.showGPU {
		if ps.GPUReq != nil && ps.GPUReq.Value() > 0 {
			gpuLimVal := int64(0)
			if ps.GPULimit != nil {
				gpuLimVal = ps.GPULimit.Value()
			}
			row = append(row, fmt.Sprintf("%d / %d", ps.GPUReq.Value(), gpuLimVal))
		} else {
			row = append(row, "—")
		}
	}
	row = append(row, getStatusIcon(ps.Status)+ps.Status)

	metrics := ResourceMetrics{
		CPURequest:  float64(ps.CPUReq.MilliValue()) / 1000.0,
		CPULimit:    float64(ps.CPULimit.MilliValue()) / 1000.0,
		CPUUsage:    float64(ps.CPUUsage.MilliValue()) / 1000.0,
		CPUCapacity: float64(ps.CPULimit.MilliValue()) / 1000.0,
		MemRequest:  float64(ps.MemReq.Value()),
		MemLimit:    float64(ps.MemLimit.Value()),
		MemUsage:    float64(ps.MemUsage.Value()),
		MemCapacity: float64(ps.MemLimit.Value()),
		NoUsage:     ps.NoUsage,
	}
	return row, metrics
}
