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
	core "gitlab.com/davidxarnold/glance/pkg/core"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/rest"
)

// GlanceConfig contains options and configurations needed by glance.
//
// NOTE: Core domain types such as NodeStats, Totals, and Glance have been
// moved to pkg/core. To preserve compatibility inside this package and for
// external callers importing pkg/cmd, we re-export them as type aliases
// below.
type GlanceConfig struct {
	configFlags *genericclioptions.ConfigFlags
	restConfig  *rest.Config
	// output is how the node view prints its result (-o, --no-headers).
	output outputOptions
	genericclioptions.IOStreams
}

// Re-export core domain types so existing code referring to cmd.NodeStats,
// cmd.Totals, etc. continues to compile while the canonical definitions live
// in pkg/core.

type (
	NodeStats   = core.NodeStats
	NodeMap     = core.NodeMap
	PodInfo     = core.PodInfo
	ClusterInfo = core.ClusterInfo
	Totals      = core.Totals
	Glance      = core.Glance
)

// Table column headers shared by the static and live renderers.
const (
	headerNode           = "NODE"
	headerNamespace      = "NAMESPACE"
	headerStatus         = "STATUS"
	headerCPURequests    = "CPU REQUESTS/LIMITS"
	headerCPUUsage       = "CPU USAGE/LIMITS"
	headerMemoryRequests = "MEMORY REQUESTS/LIMITS"
	headerMemoryUsage    = "MEMORY USAGE/LIMITS"
	headerGPUModel       = "GPU MODEL"
	headerFree           = "FREE"
	headerPod            = "POD"
	headerPods           = "PODS"
	headerDeployment     = "DEPLOYMENT"
	headerGPURequests    = "GPU REQ/LIMIT"
	headerAge            = "AGE"
	headerQOS            = "QOS"
)

// Structured log field keys used when reporting cloud metadata lookups.
const (
	logFieldNode        = "node"
	logFieldProvider    = "provider"
	logFieldProviderID  = "provider_id"
	logFieldInstanceKey = "instance_key"
)

// Status icons and labels, and sort mode names, shared by the static views
// and the TUI.
const (
	// Status icons
	statusReady    = "✓"
	statusNotReady = "⊘"
	statusRunning  = "●"
	statusPending  = "○"
	statusFailed   = "✗"

	// Status text labels
	nodeStatusReady    = "Ready"
	nodeStatusNotReady = "NotReady"

	// Sort mode names, shared by --sort-by in live mode and the static views.
	sortByStatus = "status"
	sortByName   = "name"
	sortByCPU    = "cpu"
	sortByMemory = "memory"
)
