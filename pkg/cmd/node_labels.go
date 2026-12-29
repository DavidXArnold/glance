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
	"strings"
)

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
