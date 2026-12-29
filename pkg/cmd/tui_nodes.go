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
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"github.com/spf13/viper"
	"gitlab.com/davidxarnold/glance/pkg/cloud"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	glanceutil "gitlab.com/davidxarnold/glance/pkg/util"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsV1beta1api "k8s.io/metrics/pkg/apis/metrics/v1beta1"
)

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
		header = append(header, headerAge)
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
