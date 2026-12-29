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
	log "github.com/sirupsen/logrus"
)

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
