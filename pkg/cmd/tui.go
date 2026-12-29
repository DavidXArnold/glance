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
	"strings"
	"time"

	ui "github.com/gizak/termui/v3"
	"github.com/gizak/termui/v3/widgets"
	log "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"gitlab.com/davidxarnold/glance/pkg/cloud"
	glanceutil "gitlab.com/davidxarnold/glance/pkg/util"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

const (
	// Default limits for large cluster support
	defaultNodeLimit      = 20
	defaultPodLimit       = 100
	defaultMaxConcurrent  = 50
	largeClusterThreshold = 100
)

const (
	// tuiCommandName is the name of the TUI subcommand.
	tuiCommandName = "tui"
	// liveAlias is the TUI's former name, kept as an alias with the same
	// flags until it is deprecated.
	liveAlias = "live"
	// liveRenamedNotice is printed when the TUI is started by its old name.
	liveRenamedNotice = `Note: "kubectl glance live" is now "kubectl glance tui". ` +
		`The live name still works, but it will be deprecated in a future release.`
)

// NewTUICmd creates the tui subcommand, which also answers to its former
// name, live.
func NewTUICmd(gc *GlanceConfig) *cobra.Command {
	var refreshInterval int
	var nodeLimit int
	var podLimit int
	var maxConcurrent int
	var sortBy string
	var watchCache bool

	cmd := &cobra.Command{
		Use:     tuiCommandName,
		Aliases: []string{liveAlias},
		Short:   "Display live resource usage in an interactive terminal UI",
		Long: `Display a continuously updating terminal UI (TUI) showing Kubernetes resource allocation and usage.

This command used to be called "live". "kubectl glance live" still works, with
the same flags, but the live name will be deprecated in a future release.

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
			if cmd.CalledAs() == liveAlias {
				fmt.Fprintln(cmd.ErrOrStderr(), liveRenamedNotice)
			}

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
			case sortByName:
				sortMode = SortByName
			case sortByCPU:
				sortMode = SortByCPU
			case sortByMemory, "mem":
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
			// press ←→ in the TUI to cycle namespaces, or "n" for the
			// namespaces view.

			return runTUI(cmd.Context(), k8sClient, gc, time.Duration(refreshInterval)*time.Second,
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

func runTUI(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	gc *GlanceConfig,
	refreshInterval time.Duration,
	nodeLimit, podLimit, maxConcurrent int,
	sortMode SortMode,
	initialNamespace string,
	useWatchCache bool,
) error {
	// Ensure configuration is initialized so that the TUI honors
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

	state := &TUIState{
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

// watchCacheSyncTimeout bounds the initial cache sync. Listing every pod in a
// very large cluster can take a while; past this, fall back to listing.
const watchCacheSyncTimeout = 2 * time.Minute

// startWatchCache starts an informer cache for the TUI. It uses a client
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
