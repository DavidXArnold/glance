/*
Copyright 2020 David Arnold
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
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/mitchellh/go-homedir"
	log "github.com/sirupsen/logrus"
	"gitlab.com/davidxarnold/glance/pkg/cloud"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	glanceutil "gitlab.com/davidxarnold/glance/pkg/util"
	v "gitlab.com/davidxarnold/glance/version"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/kubernetes"
	metricsV1beta1api "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"k8s.io/cli-runtime/pkg/genericclioptions"
)

const (
	providerAWS  = "aws"
	providerGCE  = "gce"
	clusterLabel = "cluster"
)

var (
	cfgFile    string
	configPath string
)

// initConfig reads in config file and ENV variables if set.
func initConfig() {
	if cfgFile != "" {
		// Use config file from the flag.
		configPath = cfgFile
		viper.SetConfigFile(configPath)
	} else {
		// Find home directory.
		home, err := homedir.Dir()
		if err != nil {
			// If we cannot determine the home directory, log and continue without
			// a default config path. Glance will still run using flags/env.
			log.WithError(err).Warn("unable to determine home directory for glance config; proceeding without ~/.glance")
		} else {
			// Use ~/.glance/config (YAML by default) as the primary config file.
			configDir := filepath.Join(home, ".glance")
			if err := os.MkdirAll(configDir, 0750); err != nil {
				log.WithError(err).Warnf("unable to create config directory %q; proceeding without persistent config", configDir)
			} else {
				configPath = filepath.Join(configDir, "config")
				viper.SetConfigFile(configPath)
			}
		}
	}

	viper.AutomaticEnv() // read in environment variables that match

	// If using an extension-less config path (e.g., ~/.glance/config),
	// tell viper to treat it as YAML so it can be read successfully.
	if configPath != "" && filepath.Ext(configPath) == "" {
		viper.SetConfigType("yaml")
	}

	// If a config file is found, read it in (ignore errors - config is optional)
	_ = viper.ReadInConfig()

	// Set default values for configuration options.
	//
	// NOTE: We intentionally do not set defaults for show-node-version,
	// show-node-age, or show-node-group here so that static output can
	// distinguish between "unset" (preserve legacy behavior) and
	// "explicitly configured". In practice this means:
	//   - live view still treats the zero value (false) as "hidden by default"
	//   - static view will continue to show VERSION unless the user
	//     explicitly disables it via config or flag.
	viper.SetDefault("cloud-cache-ttl", 5*time.Minute)
	viper.SetDefault("cloud-cache-disk", false)
	viper.SetDefault("filter-node-group", "")
	viper.SetDefault("filter-capacity-type", "")

	// Configure logging after config is loaded
	configureLogging()
}

// saveSettings sets each config key in settings to its value, in viper and in
// the config file. The file keeps everything else it holds, and nothing else
// is written to it. In particular this run's command-line flags, such as -l
// or -o, are not saved: writing viper's whole state used to make them the
// defaults for every later run.
func saveSettings(settings map[string]any) {
	for key, value := range settings {
		viper.Set(key, value)
	}
	if configPath == "" {
		log.Debug("no config file path set; skipping config write")
		return
	}
	if err := writeSettings(configPath, settings); err != nil {
		log.WithError(err).Debug("Failed to save settings")
	}
}

// writeSettings sets keys in the YAML config file at path, creating the file
// and its directory when they do not exist. It leaves a file it cannot read
// alone, so that a typo in the file does not cost the rest of it.
func writeSettings(path string, settings map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	file := viper.New()
	file.SetConfigFile(path)
	if filepath.Ext(path) == "" {
		file.SetConfigType("yaml")
	}
	if err := file.ReadInConfig(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("failed to read config file %s: %w", path, err)
	}
	for key, value := range settings {
		file.Set(key, value)
	}
	if err := file.WriteConfigAs(path); err != nil {
		return fmt.Errorf("failed to write config file %s: %w", path, err)
	}
	return nil
}

// configureLogging sets up logging based on GLANCE_LOG_LEVEL env var or config file
func configureLogging() {
	// Get log level from environment variable or config file
	// Environment variable takes precedence
	logLevel := os.Getenv("GLANCE_LOG_LEVEL")
	if logLevel == "" {
		logLevel = viper.GetString("log-level")
	}
	if logLevel == "" {
		logLevel = "warn" // default to warn - minimal output
	}
	logLevel = strings.ToLower(logLevel)

	// Parse and set log level
	level, err := log.ParseLevel(logLevel)
	if err != nil {
		level = log.WarnLevel
	}
	log.SetLevel(level)

	// Only create log file if level is debug, info, or trace (not for warn/error/fatal)
	// Logrus levels: Panic=0, Fatal=1, Error=2, Warn=3, Info=4, Debug=5, Trace=6
	if level >= log.InfoLevel {
		// Determine log directory - prefer ~/.glance/, fall back to /tmp
		logDir := ""
		home, homeErr := homedir.Dir()
		if homeErr == nil {
			glanceDir := filepath.Join(home, ".glance")
			if err := os.MkdirAll(glanceDir, 0750); err == nil {
				logDir = glanceDir
			}
		}
		if logDir == "" {
			logDir = os.TempDir()
		}

		// Create log file: <log-level>-glance.log. Use the parsed level rather
		// than the raw input so the file name is always a known level name.
		logFileName := fmt.Sprintf("%s-glance.log", level.String())
		logFilePath := filepath.Clean(filepath.Join(logDir, logFileName))

		// #nosec G304 G703 -- path is constructed from controlled inputs (home dir + parsed log level)
		logFile, err := os.OpenFile(logFilePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err == nil {
			log.SetOutput(logFile)
			log.SetFormatter(&log.TextFormatter{
				FullTimestamp: true,
			})
		}
	} else {
		// For warn/error/fatal, output to stderr
		log.SetOutput(os.Stderr)
		log.SetFormatter(&log.TextFormatter{
			FullTimestamp: true,
		})
	}
}

// NewGlanceConfig provides an instance of GlanceConfig with default values.
func NewGlanceConfig() (gc *GlanceConfig, err error) {
	cf := genericclioptions.NewConfigFlags(true)
	return &GlanceConfig{
		configFlags: cf,
	}, nil
}

// setupGlanceFlags configures persistent flags for the glance command.
func setupGlanceFlags(cmd *cobra.Command, labelSelector, fieldSelector, output *string, cloudInfo *bool) {
	cmd.PersistentFlags().StringVar(
		fieldSelector, "field-selector", "",
		"Selector (field query) to filter on, supports '=', '==', and '!='."+
			"(e.g. --field-selector key1=value1,key2=value2). "+
			"The server only supports a limited number of field queries per type.")
	_ = viper.BindPFlag("field-selector", cmd.PersistentFlags().Lookup("field-selector"))
	cmd.PersistentFlags().StringVarP(
		labelSelector, "selector", "l", "",
		"Selector (label query) to filter on, supports '=', '==', and '!='.(e.g. -l key1=value1,key2=value2)")
	cmd.PersistentFlags().StringVarP(
		output, "output", "o", outputFormatPretty,
		"Output format. One of: txt|pretty|wide|json|yaml, and for the node view dash|pie|chart. "+
			"wide is txt with every optional column")
	cmd.PersistentFlags().BoolVarP(
		cloudInfo, "show-cloud-provider", "c", false,
		"Show cloud provider columns (AWS/GCP instance type, region, capacity type). "+
			"Off by default; enabling it calls the cloud provider API")

	// Static node-column visibility flags. These mirror the live view toggles
	// but are exposed as CLI options for the top-level glance command. Flags
	// override values from the config file and environment.
	var showNodeVersion bool
	var showNodeAge bool
	var showNodeGroup bool
	cmd.PersistentFlags().BoolVar(&showNodeVersion,
		"show-node-version", false, "Show node version column in static output")
	cmd.PersistentFlags().BoolVar(&showNodeAge, "show-node-age", false, "Show node age column in static output")
	cmd.PersistentFlags().BoolVar(&showNodeGroup, "show-node-group", false, "Show node group/pool column in static output")

	// GPU column visibility flag
	var showGPU bool
	cmd.PersistentFlags().BoolVar(&showGPU, "show-gpu", false,
		"Show GPU resource columns. Auto-enabled when GPU nodes are detected.")

	// Extra accelerator resource names for device plugins glance does not
	// recognize out of the box.
	var gpuResources []string
	cmd.PersistentFlags().StringSliceVar(&gpuResources, "gpu-resources", nil,
		"Additional extended resource names or glob patterns to count as GPUs/accelerators "+
			"(e.g. example.com/npu,vendor.io/*)")

	// Add --raw and --exact flags (aliases)
	var showRaw bool
	var exactValues bool
	cmd.PersistentFlags().BoolVar(&showRaw, "raw", false, "Show raw Kubernetes resource values (e.g., 1500m, 2048Mi)")
	cmd.PersistentFlags().BoolVar(&exactValues, "exact", false, "Alias for --raw")

	// Static node view: fail instead of showing allocation only when the
	// metrics API is unavailable.
	cmd.Flags().Bool("require-metrics", false,
		"Fail if metrics-server (metrics.k8s.io) is unavailable instead of showing allocation without usage")

	cmd.PersistentFlags().StringVar(&cfgFile, "config", "",
		"Path to the glance config file (default ~/.glance/config)")

	cobra.OnInitialize(initConfig)

	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))

	_ = viper.BindPFlag("selector", cmd.PersistentFlags().Lookup("selector"))
	_ = viper.BindPFlag("output", cmd.PersistentFlags().Lookup("output"))
	_ = viper.BindPFlag("show-cloud-provider", cmd.PersistentFlags().Lookup("show-cloud-provider"))
	_ = viper.BindPFlag("cloud-info",
		cmd.PersistentFlags().Lookup("show-cloud-provider")) // Backwards compatibility alias
	_ = viper.BindPFlag("show-node-version", cmd.PersistentFlags().Lookup("show-node-version"))
	_ = viper.BindPFlag("show-node-age", cmd.PersistentFlags().Lookup("show-node-age"))
	_ = viper.BindPFlag("show-node-group", cmd.PersistentFlags().Lookup("show-node-group"))
	_ = viper.BindPFlag("show-gpu", cmd.PersistentFlags().Lookup("show-gpu"))
	_ = viper.BindPFlag("gpu-resources", cmd.PersistentFlags().Lookup("gpu-resources"))
	_ = viper.BindPFlag("show-raw", cmd.PersistentFlags().Lookup("raw"))
	_ = viper.BindPFlag("exact", cmd.PersistentFlags().Lookup("exact"))
	_ = viper.BindPFlags(cmd.Flags())
}

// NewGlanceCmd creates and configures the main glance cobra command.
func NewGlanceCmd() *cobra.Command {
	var (
		labelSelector string
		fieldSelector string
		output        string
		cloudInfo     bool
	)

	gc, err := NewGlanceConfig()
	if err != nil {
		// Treat configuration errors as regular errors so callers/tests can handle them.
		// Cobra will surface this via the RunE/Execute path.
		fmt.Fprintf(os.Stderr, "unable to create glance configuration: %v\n", err)
	}

	cmd := &cobra.Command{
		Use:           "glance",
		Short:         "Take a glance at your Kubernetes resources.",
		Long:          "Glance allows you to quickly look at your kubernetes resources.",
		SilenceErrors: true,
		SilenceUsage:  true,
		PreRunE: func(cmd *cobra.Command, args []string) error {
			if err := viper.BindPFlags(cmd.Flags()); err != nil {
				return fmt.Errorf("unable to initialize glance: %w", err)
			}
			return nil
		},
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if err := core.SetExtraGPUResources(viper.GetStringSlice("gpu-resources")); err != nil {
				return err
			}
			return glanceutil.SetupLogger()
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Check the output flags before contacting the cluster.
			opts, err := parseOutputOptions(cmd, nodeOutputFormats)
			if err != nil {
				return err
			}
			gc.output = opts

			// Make --exact and --raw aliases
			showRaw := showRawValues()
			viper.Set("show-raw", showRaw)
			viper.Set("exact", showRaw)

			// create the clientset
			// We resolve the REST config here to ensure flags (like --context) are respected
			rc, err := gc.configFlags.ToRESTConfig()
			if err != nil {
				return fmt.Errorf("failed to get kubernetes config: %w", err)
			}
			gc.restConfig = rc

			k8sClient, err := kubernetes.NewForConfig(gc.restConfig)
			if err != nil {
				return fmt.Errorf("failed to create kubernetes client: %w", err)
			}
			metricsClient, err := metricsclientset.NewForConfig(gc.restConfig)
			if err != nil {
				return fmt.Errorf("failed to create metrics client: %w", err)
			}

			// Errors are printed once by the entrypoint (cmd/glance.go), which
			// writes to stderr even when logs are redirected to a file.
			return GlanceK8s(cmd.Context(), k8sClient, metricsClient, gc)
		},
	}

	cmd.Version = v.Version

	setupGlanceFlags(cmd, &labelSelector, &fieldSelector, &output, &cloudInfo)
	addNoHeadersFlag(cmd)

	// Add Kubernetes config flags (Context, Kubeconfig, Namespace, etc.) to the command
	gc.configFlags.AddFlags(cmd.PersistentFlags())

	// Update the usage description for the "cluster" flag to clarify its purpose
	if clusterFlag := cmd.PersistentFlags().Lookup("cluster"); clusterFlag != nil {
		clusterFlag.Usage = "The name of the kubeconfig cluster to use (rarely needed; prefer --context)"
	}

	// Add subcommands
	cmd.AddCommand(NewTUICmd(gc))
	cmd.AddCommand(NewPodsCmd(gc))
	cmd.AddCommand(NewDeploymentsCmd(gc))
	cmd.AddCommand(NewGPUsCmd(gc))
	cmd.AddCommand(NewEfficiencyCmd(gc))

	return cmd
}

// GlanceK8s collects node allocation and usage through the given clients and
// prints the node view in gc's output format. It returns errors instead of
// exiting, so the entrypoint decides the exit code and tests can drive it
// with fake clients.
// nolint gocyclo
func GlanceK8s(
	ctx context.Context,
	k8sClient kubernetes.Interface,
	metricsClient metricsclientset.Interface,
	gc *GlanceConfig,
) error {

	nodes, err := getNodes(ctx, k8sClient)
	if err != nil {
		return fmt.Errorf("error getting Node list from host: %w", err)
	}

	if len(nodes.Items) == 0 {
		clusterName := getClusterName(gc)
		return fmt.Errorf("%s: No Nodes found", clusterName)
	}

	// The context-aware call is cancelled with the command (Ctrl-C).
	k8sver, err := discovery.ToServerVersionInterfaceWithContext(k8sClient.Discovery()).ServerVersionWithContext(ctx)
	if err != nil {
		return fmt.Errorf("failed to get server version: %w", err)
	}

	// Build pod and metrics maps using list+group patterns similar to live mode.
	podsByNode, err := buildNonTerminatedPodsByNode(ctx, k8sClient)
	if err != nil {
		return fmt.Errorf("failed to list pods: %w", err)
	}

	// Without metrics-server, requests, limits and capacity are still useful:
	// show them with usage as n/a unless --require-metrics is set.
	metricsAvailable := true
	nodeMetricsByName, err := buildNodeMetricsByName(ctx, metricsClient)
	if err != nil {
		if !isMetricsServerNotAvailable(err) {
			return fmt.Errorf("failed to get node metrics: %w", err)
		}
		log.Debugf("metrics API unavailable: %v", err)
		if viper.GetBool("require-metrics") {
			return fmt.Errorf("metrics-server (metrics.k8s.io) is not available; install the Kubernetes " +
				"metrics-server add-on or your cloud provider's metrics extension, or omit --require-metrics")
		}
		fmt.Fprintln(os.Stderr, "Warning: metrics-server (metrics.k8s.io) is not available; "+
			"showing allocation only, usage is n/a. Install metrics-server to see usage.")
		metricsAvailable = false
		nodeMetricsByName = nil
	}

	// Compute core snapshot (NodeMap + Totals) using shared aggregation logic.
	nm, totals, err := core.ComputeNodeSnapshot(nodes.Items, podsByNode, nodeMetricsByName,
		core.NodeSnapshotOptions{RequireMetrics: false})
	if err != nil {
		return err
	}
	for i := range nodes.Items {
		applyNodeMetadata(&nodes.Items[i], nm[nodes.Items[i].Name])
	}
	if !metricsAvailable {
		// Report unknown usage as null rather than zero.
		totals.TotalUsageCPU = nil
		totals.TotalUsageMemory = nil
	}

	// Set cluster info for display in summary
	totals.ClusterInfo = core.ClusterInfo{MasterVersion: k8sver.GitVersion}
	if gc.restConfig != nil {
		totals.ClusterInfo.Host = gc.restConfig.Host
	}
	totals.ClusterInfo.Context, totals.ClusterInfo.Cluster = getContextAndCluster(gc)

	// Auto-detect GPU resources: if any node has allocatable GPUs, enable
	// the GPU column unless the user explicitly set --show-gpu=false.
	if !viper.GetBool("show-gpu") && totals.TotalAllocatableGPU != nil && !totals.TotalAllocatableGPU.IsZero() {
		viper.Set("show-gpu", true)
		log.Debug("GPU resources detected, auto-enabling --show-gpu")
	}

	// Fetch cloud info asynchronously for all nodes if enabled
	if viper.GetBool("show-cloud-provider") {
		cache := cloud.NewCache(viper.GetDuration("cloud-cache-ttl"), viper.GetBool("cloud-cache-disk"))
		var cloudWg sync.WaitGroup
		for i := range nodes.Items {
			nn := nodes.Items[i].GetName()
			getCloudInfo(ctx, cache, &nodes.Items[i], nm[nn], &cloudWg)
		}
		cloudWg.Wait()
	}

	return render(&nm, &totals, gc.output)
}

// Well-known node labels read by applyNodeMetadata.
const (
	labelRegion            = "topology.kubernetes.io/region"
	labelInstanceType      = "node.kubernetes.io/instance-type"
	labelInstanceTypeBeta  = "beta.kubernetes.io/instance-type"
	labelEKSFargateProfile = "eks.amazonaws.com/fargate-profile"
	capacityTypeFargate    = "FARGATE"
)

// applyNodeMetadata fills in the node's provider ID and, from well-known
// labels, its group, region, instance type and capacity type, as live mode
// does, so that static views (such as -o wide) show them without calling a
// cloud API. With --show-cloud-provider, cloud metadata replaces them where
// it has a value.
func applyNodeMetadata(n *v1.Node, ns *NodeStats) {
	if n == nil || ns == nil {
		return
	}
	ns.ProviderID = n.Spec.ProviderID
	nodeLabels := n.Labels
	ns.NodeGroup = extractNodeGroupFromLabels(nodeLabels)
	ns.Region = nodeLabels[labelRegion]
	ns.InstanceType = nodeLabels[labelInstanceType]
	if ns.InstanceType == "" {
		ns.InstanceType = nodeLabels[labelInstanceTypeBeta]
	}
	ns.CapacityType = extractCapacityTypeFromLabels(nodeLabels)
	if profile, ok := nodeLabels[labelEKSFargateProfile]; ok {
		ns.FargateProfile = profile
		ns.CapacityType = capacityTypeFargate
	}
}

func getNodes(ctx context.Context, clientset kubernetes.Interface) (nodes *v1.NodeList, err error) {
	nodes, err = clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{
		ResourceVersion: "0",
		LabelSelector:   viper.GetString("selector"),
		FieldSelector:   viper.GetString("field-selector"),
	})
	if err != nil {
		return nil, err
	}
	return nodes, err
}

// buildNonTerminatedPodsByNode fetches all non-terminated pods once and groups
// them by node name. This mirrors the live path's list+group pattern and
// avoids per-node pod list calls.
func buildNonTerminatedPodsByNode(ctx context.Context, clientset kubernetes.Interface) (map[string][]*v1.Pod, error) {
	podsByNode := make(map[string][]*v1.Pod)

	// ResourceVersion "0" is served from the API server's watch cache.
	podList, err := clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{
		ResourceVersion: "0",
		FieldSelector:   nonTerminatedPods,
	})
	if err != nil {
		return nil, err
	}

	for i := range podList.Items {
		pod := &podList.Items[i]
		if pod.Spec.NodeName == "" {
			continue
		}
		podsByNode[pod.Spec.NodeName] = append(podsByNode[pod.Spec.NodeName], pod)
	}

	return podsByNode, nil
}

// buildNodeMetricsByName lists node metrics once and returns a map keyed by
// node name. Callers can decide how strictly to enforce metrics presence.
func buildNodeMetricsByName(
	ctx context.Context,
	metricsClient metricsclientset.Interface,
) (map[string]*metricsV1beta1api.NodeMetrics, error) {
	metricsList, err := metricsClient.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{
		ResourceVersion: "0",
	})
	if err != nil {
		return nil, err
	}

	result := make(map[string]*metricsV1beta1api.NodeMetrics, len(metricsList.Items))
	for i := range metricsList.Items {
		m := &metricsList.Items[i]
		result[m.Name] = m
	}

	return result, nil
}

// getSelectors parses the --selector (label) and --field-selector flags.
// They use different syntaxes and are sent to the API server separately, so
// each is parsed on its own. Unset flags yield selectors that match everything.
func getSelectors() (labels.Selector, fields.Selector, error) {
	labelSelector, err := labels.Parse(viper.GetString("selector"))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid label selector: %w", err)
	}

	fieldSelector, err := fields.ParseSelector(viper.GetString("field-selector"))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid field selector: %w", err)
	}

	return labelSelector, fieldSelector, nil
}

func getCloudInfo(ctx context.Context, cache *cloud.Cache, n *v1.Node, ns *NodeStats, wg *sync.WaitGroup) {
	if n.Spec.ProviderID == "" {
		log.Debugf("unable to get cloud-info for node: %v providerID not set", n.GetName())
		return
	}

	ns.ProviderID = n.Spec.ProviderID

	// Get region from node labels (available immediately)
	if region, ok := n.Labels["topology.kubernetes.io/region"]; ok {
		ns.Region = region
	}

	cp, id := glanceutil.ParseProviderID(ns.ProviderID)
	if len(id) == 0 {
		log.Debugf("invalid provider ID format: %s", ns.ProviderID)
		return
	}

	if wg == nil {
		return
	}

	wg.Add(1)
	go func() {
		defer wg.Done()

		// Normalize instance identifier for providers.
		var instanceKey string
		switch cp {
		case cloud.ProviderAWS:
			if len(id) < 3 {
				log.Debugf("invalid AWS provider ID format: %s", ns.ProviderID)
				return
			}
			instanceKey = id[2]
		case cloud.ProviderGCE:
			instanceKey = strings.Join(id, "/")
		default:
			log.Debugf("Unknown cloud provider: %v", cp)
			return
		}

		md, err := cache.GetOrFetch(ctx, cp, instanceKey)
		if err != nil {
			log.WithFields(log.Fields{
				logFieldNode:        n.GetName(),
				logFieldProvider:    cp,
				logFieldProviderID:  ns.ProviderID,
				logFieldInstanceKey: instanceKey,
			}).Warnf("failed to fetch cloud metadata: %v", err)
			return
		}
		if md == nil {
			log.WithFields(log.Fields{
				logFieldNode:        n.GetName(),
				logFieldProvider:    cp,
				logFieldProviderID:  ns.ProviderID,
				logFieldInstanceKey: instanceKey,
			}).Debug("no cloud metadata returned for node")
			return
		}

		// Also cache under the full providerID to align with live path behavior.
		cache.Set(ns.ProviderID, md)

		// Map provider-agnostic metadata onto NodeStats, keeping the values
		// read from node labels where the metadata has none.
		if md.InstanceType != "" {
			ns.InstanceType = md.InstanceType
		}
		if md.NodeGroup != "" {
			ns.NodeGroup = md.NodeGroup
		}
		if md.NodePool != "" {
			ns.NodePool = md.NodePool
		}
		if md.FargateProfile != "" {
			ns.FargateProfile = md.FargateProfile
		}
		if md.CapacityType != "" {
			ns.CapacityType = md.CapacityType
		}
	}()
}

// getClusterName returns a human-friendly cluster name for use in messages.
// It prefers the cluster name of the context in use, falling back to the
// context name, and finally a generic "cluster" label if unavailable.
func getClusterName(gc *GlanceConfig) string {
	ctxName, cluster := getContextAndCluster(gc)
	switch {
	case cluster != "":
		return cluster
	case ctxName != "":
		return ctxName
	default:
		return clusterLabel
	}
}

// isMetricsServerNotAvailable returns true if the error indicates that the
// metrics.k8s.io API is not available on the cluster (e.g., metrics-server
// is not installed or not serving).
func isMetricsServerNotAvailable(err error) bool {
	if err == nil {
		return false
	}
	// NotFound: metrics-server is not installed. ServiceUnavailable: the
	// APIService is registered but metrics-server is not serving.
	if k8serrors.IsNotFound(err) || k8serrors.IsServiceUnavailable(err) {
		return true
	}
	// Fallback to string matching for clusters that return generic errors.
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "metrics.k8s.io") && strings.Contains(msg, "could not find the requested resource") {
		return true
	}
	return false
}
