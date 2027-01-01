<p align="center">
  <img src="assets/glance-logo.png" alt="Glance Logo">
</p>

# `glance` - kubectl plugin to view cluster resource allocation and usage

[![Go Version](https://img.shields.io/badge/Go-1.26-blue.svg)](https://golang.org)
[![client-go](https://img.shields.io/badge/client--go-v0.37-blue.svg)](https://github.com/kubernetes/client-go)
[![License](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

A kubectl plugin for viewing Kubernetes cluster resource allocation, utilization, and live monitoring. Provides quick insights into CPU, memory, and GPU usage across nodes, namespaces, pods, and deployments, and shows where GPUs are wasted.

> Note: Glance is developed on GitLab at https://gitlab.com/davidxarnold/glance and mirrored to GitHub at https://github.com/DavidXArnold/glance. Please open issues and feature requests on GitLab.

## Features

- 📊 **Multiple Output Formats** - Text, Pretty tables, JSON, Dashboard, Pie charts, and more
- 🔄 **Live Monitoring** - Real-time TUI (`kubectl glance tui`) with auto-refresh for continuous observation
- 🎯 **Multiple View Modes** - Nodes (default), Namespaces with navigation, Pods, Deployments, and GPUs
- 📈 **Resource Metrics** - CPU and memory requests, limits, and actual usage with ratio formatting
- ⚖️ **Resource Efficiency** - Usage compared with requests per workload, pod, or namespace, flagging over- and under-provisioned ones
- 🎮 **GPU & Accelerator Support** - NVIDIA (including MIG and shared GPUs), AMD, Intel, AWS Neuron, Gaudi, and TPU resources with per-type counts, GPU model detection, and `--show-gpu` auto-detection
- ☁️ **Cloud Provider Integration** - Optional AWS/GCP node metadata columns, enabled explicitly via flags or TUI toggles
- 🔍 **Flexible Filtering** - Label and field selectors for targeted views
- 📏 **Value Display Options** - Human-readable ratios or raw Kubernetes resource values
- 🛠️ **Performance Optimizations** - The TUI watches nodes and pods instead of re-listing them, polls metrics at most every 10s, and static views list once


## Table of Contents

- [Installation](#installation)
  - [Krew (Recommended)](#krew-kubectl-plugin-manager)
  - [Manual Download](#manual-download)
  - [From Source](#from-source)
- [Quick Start](#quick-start)
- [Usage](#usage)
  - [Static View](#static-view)
  - [GPUs and other accelerators](#gpus-and-other-accelerators)
  - [Resource efficiency](#resource-efficiency)
  - [TUI](#tui)
- [Output Formats](#output-formats-1)
- [Filtering and Selection](#filtering-and-selection)
- [Cloud Provider Integration](#cloud-provider-integration)
- [CLI Flags Reference](#cli-flags-reference)
- [Configuration](#configuration)
- [Examples](#examples)
- [Requirements](#requirements-1)
- [Performance and Scaling](#performance-and-scaling)
- [Development](#development)
- [License](#license)

## Installation

### krew (kubectl plugin manager)

The easiest way to install glance is through [krew](https://krew.sigs.k8s.io/):

```shell
kubectl krew update
kubectl krew install glance
```

### Manual Download

Each [GitHub release](https://github.com/DavidXArnold/glance/releases) (v0.4.2 and later)
has `kubectl-glance-VERSION-OS-ARCH.tar.gz` archives and a `checksums.txt`; the
[GitLab releases](https://gitlab.com/davidxarnold/glance/-/releases) link the same files.
Extract `kubectl-glance` onto your `PATH`, and kubectl picks it up as `kubectl glance`.

### From Source

Build from source with Go 1.26 or higher:

```shell
git clone https://gitlab.com/davidxarnold/glance.git
cd glance
make build
cp target/kubectl-glance /usr/local/bin/
```

## Quick Start

```shell
# View cluster resources (pretty output is now the default)
kubectl glance

# Start live monitoring in the interactive TUI (formerly "kubectl glance live")
kubectl glance tui

# View with simple text output (no colors)
kubectl glance -o txt

# Monitor specific namespace pods in real-time
kubectl glance tui  # then press 'p' and use ←→ to navigate namespaces
```



## Usage 

### Static View

**`kubectl glance`** provides a point-in-time snapshot of cluster resources, showing allocation and utilization across nodes.

```shell
kubectl glance
```

In addition to the top-level node view, there are dedicated static commands for
pods and deployments that mirror the TUI's views but run once and exit:

```shell
# Static pods view (uses your kubeconfig context's namespace, like kubectl)
kubectl glance pods

# Static pods view for a specific namespace
kubectl glance pods -n default

# Static deployments view (kubeconfig context's namespace)
kubectl glance deployments

# Static deployments view for a specific namespace
kubectl glance deployments -n production

# Pods or deployments across all namespaces (like kubectl -A)
kubectl glance pods -A
kubectl glance deployments -A

# GPU allocation and waste: free capacity, fragmentation, pending GPU pods
kubectl glance gpus

# CPU and memory usage vs requests: over- and under-provisioned workloads
kubectl glance efficiency -A
```

These commands support the same selectors and output formats as the root
command:

```shell
# Filter by labels and show JSON (or YAML) for scripting
kubectl glance pods -l app=myapp -o json
kubectl glance pods -l app=myapp -o yaml

# Field selector + pretty output
kubectl glance deployments \
  --field-selector metadata.namespace=prod \
  -o pretty

# Busiest pods first, with QoS class, node and age (-o wide)
kubectl glance pods -A --sort-by cpu -o wide

# Deployments that are not fully ready first
kubectl glance deployments -A --sort-by status
```

`pods` and `deployments` sort with `--sort-by`: `namespace` (the default:
namespace, then name), `name`, `cpu` and `memory` (highest first; pods by
usage, with pods that have no metrics last, and deployments by requests), or
`status` (pods that are not Running or Completed, and deployments with
replicas that are not ready, first).

**Example Output (nodes, `-o pretty`):**
```

╔══════════════════════════════════════════════════════════════════════════════╗
║                       glance (<) (<)   context: prod                         ║
╠══════════════════════════════════════════════════════════════════════════════╣
║  Host: https://k8s.example.com:6443  │  Version: v1.24.3+k3s1                ║
║  Nodes: ● 1 Ready                                                            ║
╠══════════════════════════════════════════════════════════════════════════════╣
║  CPU Usage:      [░░░░░░░░░░░░░░░░░░░░░░░░░░]   2.0%  (118m / 6.0)           ║
║  CPU Allocated:  [░░░░░░░░░░░░░░░░░░░░░░░░░░]   3.3%  (200m / 6.0)           ║
║                                                                              ║
║  Mem Usage:      [██░░░░░░░░░░░░░░░░░░░░░░░░]  10.9%  (1.27Gi / 11.66Gi)     ║
║  Mem Allocated:  [░░░░░░░░░░░░░░░░░░░░░░░░░░]   1.2%  (140.00Mi / 11.66Gi)   ║
╚══════════════════════════════════════════════════════════════════════════════╝

╭────────────────┬─────────┬──────────────┬────────────────────────────┬──────────────────────────────╮
│ NODE           │ STATUS  │ VERSION      │ CPU UTILIZATION            │ MEMORY UTILIZATION           │
├────────────────┼─────────┼──────────────┼────────────────────────────┼──────────────────────────────┤
│ node-1         │ ✓ Ready │ v1.24.3+k3s1 │ ░░░░░░░░░░░░   2.0% █▅▁    │ ▓░░░░░░░░░░░  10.9% ▁█▁      │
│                │         │              │ Req: 200m  Limit: 0        │ Req: 140.00Mi  Lim: 170.00Mi │
├────────────────┼─────────┼──────────────┼────────────────────────────┼──────────────────────────────┤
│ CLUSTER TOTALS │ 1 node  │              │ Usage:   2.0%  Req:   3.3% │ Usage:  10.9%  Req:   1.2%   │
│                │         │              │ 118m / 6.0                 │ 1.27Gi / 11.66Gi             │
╰────────────────┴─────────┴──────────────┴────────────────────────────┴──────────────────────────────╯

Legend: ■ <50%  ■ 50-75%  ■ 75-90%  ■ >90%  Sparkline: Req→Usage→Limit
```

#### Output Formats

Choose from multiple output formats to suit your workflow:

| Format | Flag | Description |
|--------|------|-------------|
| **Pretty** | `pretty` (default) | Colorful table with cluster summary, progress bars, and status icons |
| **Text** | `txt` | Clean ASCII table with borders, utilization percentages, and capacity summary |
| **Wide** | `wide` | `txt` with every optional column, without separate flags |
| **JSON** | `json` | Machine-readable JSON for scripting/automation |
| **YAML** | `yaml` | The same data and field names as JSON, as YAML |
| **Dashboard** | `dash` | Terminal dashboard with visual elements (node view only) |
| **Pie Chart** | `pie` | Resource allocation pie chart visualization (node view only) |
| **Chart** | `chart` | Not implemented yet (node view only) |

`-o wide` adds, for nodes: VERSION, AGE, GROUP, the GPU columns, and PROVIDER,
REGION, INSTANCE TYPE and CAPACITY. These come from the node's provider ID and
well-known labels (`eks.amazonaws.com/nodegroup`, `cloud.google.com/gke-nodepool`,
`agentpool`, `kops.k8s.io/instancegroup`, `topology.kubernetes.io/region`,
`node.kubernetes.io/instance-type`, and the EKS, Karpenter and GKE spot labels),
so wide output does not call a cloud API; add `--show-cloud-provider` for
metadata from the AWS or GCP API. For pods, wide adds the GPU column, QOS, NODE
and AGE; for deployments, the GPU column and AGE. The optional columns appear
where their flags (such as `--show-node-age` and `--show-gpu`) put them, and
the pod and deployment columns that have no flag (QOS, NODE, AGE) come last.
`gpus` and `efficiency` have no optional columns, so `wide` is the same as
`txt` there.

`--no-headers` prints only the table rows, without title, column headers,
borders, totals or summary, as plain space-aligned columns like `kubectl
--no-headers`. Every cell is a single field (`250m/1.0`, `Ready`, `<none>`), so
each row has one field per column and `awk` finds every column at the same
position. It works with `txt`, `pretty` and `wide`, on the node view, `pods`,
`deployments` and `efficiency`; JSON and YAML ignore it.

An unknown `-o` value is an error (`invalid output format "yml": use one of
...`) rather than a fallback to another format.

**Examples:**
```shell
# Default pretty output with cluster summary and visual indicators
kubectl glance

# Simple text output with ASCII borders
kubectl glance -o txt

# Every node column: version, age, group, GPU, provider, region, instance type
kubectl glance -o wide

# One plain line per node, for scripts
kubectl glance --no-headers | awk '{print $1, $2}'

# JSON or YAML output for automation
kubectl glance -o json | jq '.Totals.TotalUsageCPU'
kubectl glance -o yaml

# Visual dashboard
kubectl glance -o dash

# Pie chart visualization
kubectl glance -o pie
```

#### Static View Options

```shell
# Default: cloud provider columns are hidden
kubectl glance
# Show cloud provider columns (AWS/GCP node details)
kubectl glance --show-cloud-provider=true
# Explicitly hide cloud info columns (overriding config)
kubectl glance --show-cloud-provider=false

# Show raw Kubernetes values instead of human-readable (e.g., 1500m vs 1.5)
kubectl glance --raw            # --exact is an alias

# Control node columns in static output (top-level kubectl glance)
# VERSION is shown by default unless explicitly disabled.
# AGE and GROUP are only shown when enabled.
kubectl glance --show-node-age             # add AGE column
kubectl glance --show-node-group           # add GROUP column
kubectl glance --show-node-version=false   # hide VERSION column
kubectl glance --show-gpu                  # show GPU columns (auto-enabled when GPUs detected)
kubectl glance --gpu-resources 'example.com/npu,vendor.io/*'  # count extra device-plugin resources as GPUs

# Combine options
kubectl glance -c -o pretty --raw --show-node-age --show-node-group
```

### GPUs and other accelerators

Glance recognizes these extended resources as accelerators:

| Vendor | Resources |
|---|---|
| NVIDIA | `nvidia.com/gpu`, `nvidia.com/gpu.shared` (time-slicing/MPS), `nvidia.com/mig-*` (MIG slices) |
| AMD | `amd.com/gpu` |
| Intel | `gpu.intel.com/i915`, `gpu.intel.com/xe` |
| AWS | `aws.amazon.com/neuron`, `aws.amazon.com/neurondevice`, `aws.amazon.com/neuroncore` |
| Habana | `habana.ai/gaudi` |
| Google | `google.com/tpu` |
| Any | resources ending in `/gpu`, plus anything passed with `--gpu-resources` |

Counts are kept per resource type, so a node with one full GPU and seven MIG
slices shows `1 / 1 gpu, 3 / 7 mig-1g.10gb` rather than a misleading `4 / 8`.
Requests follow the scheduler's rules: init containers, sidecars, and pod
overhead are included.

#### Finding wasted GPUs

`kubectl glance gpus` (aliases `gpu`, `accelerators`) shows where GPUs are
allocated and where they are wasted. Press `G` in the TUI for the same view.

```shell
kubectl glance gpus                  # pools, GPU nodes, pending GPU pods, findings
kubectl glance gpus -l pool=gpu      # only nodes matching a label selector
kubectl glance gpus -o json          # machine-readable report
```

It reports:

- **GPU pools**: per GPU model and accelerator type, how many devices are
  requested and free, and the **largest free block**: the most free devices
  on any one schedulable node. For example, eight nodes with one free GPU each
  have 8 free GPUs but cannot run a 4-GPU job.
- **GPU nodes**: per node, requested and allocatable devices, free devices,
  and how many GPU and non-GPU pods it runs. DaemonSet pods (device plugins,
  exporters) and static pods (such as kube-proxy on GKE) are not counted.
- **Pending GPU pods**: unscheduled pods requesting accelerators, how long
  they have waited, the scheduler's reason, and whether a single node has
  enough free devices of that type (this check ignores taints and affinity).
- **Findings**: idle GPU nodes, idle GPUs on nodes busy with non-GPU pods,
  fragmented capacity (enough free GPUs in total but not on one node), pods
  that need more GPUs than are free, and free GPUs stuck on cordoned or
  NotReady nodes.

This is based on pod requests, not measured GPU utilization: a GPU that is
requested but idle still counts as allocated.

The **GPU MODEL** column comes from node labels, checked in this order:
`nvidia.com/gpu.product` (NVIDIA GPU Feature Discovery / GPU Operator),
`cloud.google.com/gke-accelerator` (GKE), and
`karpenter.k8s.aws/instance-gpu-name` (Karpenter on AWS). Nodes without these
labels show `unknown`. The cluster summary in `-o pretty` breaks allocation
down by model and resource type.

### Resource efficiency

`kubectl glance efficiency` (alias `eff`) compares what workloads use with what
they request, the most unused CPU first. Press `e` in the TUI's Namespaces,
Pods, or Deployments view for the same comparison.

```shell
kubectl glance efficiency                     # workloads in the current namespace
kubectl glance efficiency -A --sort-by memory # whole cluster, most unused memory first
kubectl glance efficiency -A --by namespace   # one row per namespace
kubectl glance efficiency --by pod -l app=web # individual pods
kubectl glance efficiency -A -o json          # CPU in millicores, memory in bytes
```

```
┌───────────┬───────────────────┬────────────────┬──────────────┬─────────┬────────────┬─────────────────────┬─────────┬────────────┬────────────────────────────────┐
│ NAMESPACE │ WORKLOAD          │ PODS           │ CPU USED/REQ │ CPU EFF │ CPU UNUSED │ MEM USED/REQ        │ MEM EFF │ MEM UNUSED │ FINDINGS                       │
├───────────┼───────────────────┼────────────────┼──────────────┼─────────┼────────────┼─────────────────────┼─────────┼────────────┼────────────────────────────────┤
│ eff       │ deployment/idle   │ 2              │ 0 / 400m     │ 0%      │ 400m       │ 636.00Ki / 512.00Mi │ 0%      │ 511.38Mi   │ cpu over, mem over             │
│ eff       │ deployment/hot    │ 1              │ 200m / 50m   │ 400%    │ 0          │ 344.00Ki / 16.00Mi  │ 2%      │ 15.66Mi    │ cpu under, cpu near limit      │
│ eff       │ statefulset/noreq │ 1              │ 0 / none     │ —       │ —          │ 320.00Ki / none     │ —       │ —          │ cpu no request, mem no request │
└───────────┴───────────────────┴────────────────┴──────────────┴─────────┴────────────┴─────────────────────┴─────────┴────────────┴────────────────────────────────┘
```

- **EFF** is usage ÷ requests. **UNUSED** is the requested amount left idle, added up
  per pod so a busy replica does not hide an idle one.
- **Workloads** are the pods' controllers: Deployments, StatefulSets, DaemonSets, Jobs,
  or the pod itself when it has none.

| Finding | Meaning |
|---|---|
| `over` | Uses under 20% of its request, with at least 100m CPU or 128Mi unused |
| `under` | Uses more than its request, by at least 10m CPU or 16Mi |
| `near limit` | A container uses at least 90% of its own limit (CPU throttling or OOM kill risk) |
| `no request` | At least one pod has no request for the resource |

Usage is a snapshot from metrics-server, which is required, not a history. Treat
findings as places to look, and check peak usage before lowering a request. Pods
without metrics yet, such as pending ones, are counted but not compared; finished
pods are skipped.

### TUI

**`kubectl glance tui`** provides a continuously updating TUI (Terminal User Interface) for real-time cluster monitoring, similar to `kubectl top` but with much richer information and multiple view modes.

```shell
kubectl glance tui
```

> **Formerly `kubectl glance live`.** `live` still works, with the same flags, and
> prints a one-line reminder that the command is now `tui`. The `live` name will be
> deprecated in a future release.

**Features:**
- 🔄 Auto-refresh every 2 seconds (configurable)
- 🎯 Five view modes
- ⌨️ Keyboard-driven navigation
- 📊 Live resource metrics from metrics-server
- 📊 Visual progress bars with color indicators (🟢🟡🔴)
- 📈 Cluster summary dashboard showing aggregate stats
- ✓ Status icons for nodes, pods, and deployments
- 🎨 Color-coded rows based on utilization levels
- 🎛️ Interactive toggles for display options
- 📱 Terminal responsive

#### View Modes

Switch between views using keyboard shortcuts:

| Key | View | Description |
|-----|------|-------------|
| **o** | Nodes | Node capacity, allocation, and current usage across cluster (**default**) |
| **n** | Namespaces | Resource requests, limits, and usage per namespace (navigate with ↑↓, Enter to view) |
| **p** | Pods | Resource requests, limits, and usage per pod with namespace selection |
| **d** | Deployments | Deployment resources, replica counts, and availability status |
| **G** | GPUs | GPU pools, GPU nodes, pending GPU pods, and wasted-GPU findings (see [Finding wasted GPUs](#finding-wasted-gpus)) |

**Default View:** Nodes view shows cluster-wide node status on startup.

**Namespace Navigation:**
- In **Namespaces view**: Use ↑↓ arrows to select a namespace, press Enter to view pods in that namespace
- In **Pods/Deployments views**: Use ←→ arrows to cycle through namespaces
- Use kubectl's `-n` / `--namespace` flag to start in a specific namespace (default: your kubeconfig context's namespace)

**Sort Modes:**

You can configure sort order via both flags and keys:

```shell
# CLI flag (applies at startup)
kubectl glance tui --sort-by=status   # or: name|cpu|memory
```

At runtime in the TUI, use keys `1`–`4` to switch sort mode:
- `1` – Status
- `2` – Name
- `3` – CPU
- `4` – Memory

#### Keyboard Controls

| Key | Action |
|-----|--------|
| `n` | Switch to **Namespaces** view |
| `p` | Switch to **Pods** view |
| `o` | Switch to **Nodes** view |
| `d` | Switch to **Deployments** view |
| `G` | Switch to **GPUs** view (pools, GPU nodes, pending GPU pods, findings) |
| `e` | Toggle **efficiency** (usage vs requests) in the Namespaces, Pods, and Deployments views |
| `b` | Toggle **progress bars** on/off |
| `%` | Toggle **percentages** on progress bars |
| `r` | Toggle **raw data** display (e.g., "1500m" vs "1.5 / 2.0") |
| `c` | Toggle **compact mode** (hide summary and help) |
| `w` | Toggle **cloud info** columns (Provider, Region, Instance Type, Capacity) |
| `v` | Toggle **node version** column (Kubelet version) |
| `a` | Toggle **node age** column (time since creation) |
| `g` | Toggle **node group/pool** column |
| `u` | Toggle **GPU resource** columns (requests/allocatable) |
| `1` | Sort by **Status** |
| `2` | Sort by **Name** |
| `3` | Sort by **CPU** |
| `4` | Sort by **Memory** |
| `?` / `h` | Open the **settings panel** (all toggles, plus node and pod display limits); `s` saves, `Esc` closes |
| `↑↓` | Select namespace (in Namespaces view) |
| `Enter` | View pods for selected namespace (in Namespaces view) |
| `←→` | Navigate namespaces (in Pods/Deployments view) |
| `q` | Quit the TUI |

#### Display Features

**Progress Bars:**
- Visual bars under each resource metric (CPU request, limit, usage; Memory request, limit, usage)
- Shows resource utilization at a glance with filled/unfilled blocks
- Toggle with `b` key
- Optional percentage display with `%` key

**Menu Bar:**
- Bottom menu shows current toggle states with checkboxes (☑/☐)
- Indicates which features are enabled/disabled
- Always visible for quick reference
- Status bar also shows the active sort mode and the sort keybinds (`[1]status [2]name [3]cpu [4]memory`) so users can easily change ordering.

**Compact Mode:**
- Toggle with `c` key
- Hides detailed help text to maximize data display area
- Useful for smaller terminals or when focused on metrics

#### TUI Examples

```shell
# Start the TUI with default settings
kubectl glance tui

# Custom refresh interval (5 seconds)
kubectl glance tui -r 5
kubectl glance tui --refresh 10

# Workflow examples:
# 1. Start in namespaces view, toggle bars and percentages
kubectl glance tui
# Press 'b' to see progress bars
# Press '%' to add percentages to bars

# 2. Monitor specific namespace pods
kubectl glance tui
# Press 'p' to switch to pods view
# Use ←→ to navigate to your namespace

# 3. Compact mode for smaller terminals
kubectl glance tui
# Press 'c' to enable compact mode
# Press 'b' to hide bars if needed

# 4. Node monitoring with visual feedback
kubectl glance tui
# Press 'o' for nodes view
# Progress bars show capacity utilization
```

#### Screen Layout

The TUI has four parts, top to bottom:

1. **Summary bar**: context, cluster/provider, node and pod counts, and the
   current namespace (Pods and Deployments views).
2. **Table** for the current view. With progress bars on (`b`), each
   resource row gets bars underneath, colored by utilization.
3. **Status bar**: view name, refresh time, sort mode, and how many
   nodes/pods are shown when a limit applies (e.g. `Viewing Nodes: 20/150`).
4. **Menu**: view keys, toggles, and sort keys.

**Color Indicators** (TUI progress bars):
- 🟢 Green: < 50% utilization
- 🟡 Yellow: 50-90% utilization
- 🔴 Red: > 90% utilization

**Status Icons:**
- ✓ Ready / ⊘ NotReady (nodes)
- ● Running / ○ Pending / ✗ Failed (pods)
- ✓ Ready / ✗ NotReady / ○ Partial (deployments)

The bars use Unicode block characters (█ for filled, ░ for empty) to provide instant visual feedback on resource utilization.

#### What Each View Shows

**Namespaces View** (`n`)
- Lists all namespaces in the cluster
- CPU and memory requests/limits/usage per namespace
- Pod count per namespace
- Sorted alphabetically

**Pods View** (`p`)
- Lists all pods in selected namespace
- CPU and memory requests/limits/usage per pod
- Pod status (Running, Pending, etc.)
- Navigate namespaces with ←→ arrows

**Nodes View** (`o`)
- Lists all nodes in the cluster
- Node capacity (total available resources)
- Allocated resources (sum of pod requests)
- Actual usage from metrics-server
- Pod count per node

**Deployments View** (`d`)
- Lists all deployments in selected namespace
- Total resource requests/limits across all replicas
- Desired replica count
- Ready replica count
- Available replica count
- Navigate namespaces with ←→ arrows

**GPUs View** (`G`)
- GPU pools per model and accelerator type: requested, free, and the largest free block
- GPU nodes with free devices and GPU vs. non-GPU pod counts
- Pending GPU pods and whether they fit
- Findings: idle GPU nodes, fragmentation, and unavailable free GPUs

## Output Formats

Glance supports multiple output formats for different use cases:

### Text Format
Clean ASCII table with borders, status column, utilization percentages, and cluster capacity summary. Ideal for environments without color support or for piping to other tools.

```shell
kubectl glance -o txt
```

**Features:**
- ASCII box borders for clear structure
- Sorted node output for consistency
- CPU % and MEM % utilization columns
- Node status column (Ready/NotReady)
- Cluster capacity summary section

### Wide Format
The text table with every optional column, as with `kubectl get -o wide`.
Nodes get VERSION, AGE, GROUP, the GPU columns, and PROVIDER, REGION,
INSTANCE TYPE and CAPACITY, read from the node's provider ID and labels;
pods get the GPU column, QOS, NODE and AGE; deployments get the GPU column
and AGE.

```shell
kubectl glance -o wide
kubectl glance pods -A -o wide
```

### Plain rows for scripts (`--no-headers`)
With `--no-headers`, the `txt`, `pretty` and `wide` tables print only their
rows: no title, column headers, borders, totals or summary. Columns are
separated by spaces, like `kubectl --no-headers`, and every cell is a single
field, so each row has one field per column:

- Ratios have no spaces: `250m/1.0`, `256.00Mi/512.00Mi`.
- Status icons are left out: `Ready`, `Partial`, `NotReady`.
- Empty cells print as `<none>`, and usage with no metrics as `<unknown>`, as
  in `kubectl top`.
- Other words are joined with hyphens: `cpu-no-request,mem-no-request`.

```shell
# Names of nodes that are not Ready
kubectl glance --no-headers | awk '$2 != "Ready" {print $1}'

# Count pods per namespace
kubectl glance pods -A --no-headers | awk '{print $1}' | sort | uniq -c

# CPU requests/limits of each pod
kubectl glance pods -A --no-headers | awk '{print $1 "/" $2, $3}'

# Deployments that are not fully ready
kubectl glance deployments -A --no-headers | awk '$3 != "Ready" {print $1 "/" $2}'

# Ten busiest pods by memory
kubectl glance pods -A --sort-by memory --no-headers | head -10
```

### Pretty Format (default)
Full-featured colored output with cluster summary dashboard, progress bars, and status indicators. Best for interactive terminal sessions.

```shell
kubectl glance
kubectl glance -o pretty
```

**Features:**
- 📊 Cluster summary dashboard with aggregate CPU/memory stats
- 📈 Visual progress bars with utilization percentages
- 🟢🟡🔴 Color-coded indicators based on thresholds (<50% green, 50-90% yellow, >90% red)
- ✓/⊘ Status icons for node health
- 📉 Sparkline trend indicators
- Grouped display (NotReady nodes shown first)
- Color-coded utilization cells

### JSON Format
Machine-readable JSON output perfect for automation, monitoring systems, and scripting.

```shell
kubectl glance -o json

# Example: Extract total CPU usage with jq
kubectl glance -o json | jq -r '.Totals.TotalUsageCPU'

# Example: Get all node stats
kubectl glance -o json | jq '.Nodes'

# Example: GPU allocation per model and accelerator type
kubectl glance -o json | jq '.Totals.GPUGroups'
```

**JSON Structure (simplified):**
```json
{
  "Nodes": {
    "node-1": {
      "Status": "Ready",
      "ProviderID": "aws:///us-west-2a/i-1234567890abcdef0",
      "Region": "us-west-2",
      "InstanceType": "m5.large",
      "NodeGroup": "eks-nodegroup-1",
      "CapacityType": "ON_DEMAND",
      "AllocatableCPU": "4",
      "AllocatableMemory": "8053040Ki",
      "AllocatedCPUrequests": "1.25",
      "AllocatedCPULimits": "2.0",
      "AllocatedMemoryRequests": "396Mi",
      "AllocatedMemoryLimits": "1024Mi",
      "UsageCPU": "0.186",
      "UsageMemory": "1172Mi"
    }
  },
  "Totals": {
    "TotalAllocatableCPU": "4",
    "TotalAllocatableMemory": "8053040Ki",
    "TotalUsageCPU": "0.186",
    "TotalUsageMemory": "1172Mi"
  }
}
```

`ProviderID` comes from the node spec, and `NodeGroup`, `Region`,
`InstanceType` and `CapacityType` from well-known node labels; with
`--show-cloud-provider`, metadata from the AWS or GCP API replaces them where
it has a value.

### YAML Format
The same data and field names as `-o json`, as YAML, for every static view:

```shell
kubectl glance -o yaml
kubectl glance pods -n production -o yaml
kubectl glance efficiency -A -o yaml
```

### Dashboard Format
Terminal-based dashboard with visual elements and organized sections.

```shell
kubectl glance -o dash
```

### Chart Formats
Visual representations of resource utilization:

```shell
# Pie chart showing resource distribution
kubectl glance -o pie
```

`-o chart` is reserved for charts that are not implemented yet; it exits with
an error.

## Filtering and Selection

Filter resources using Kubernetes label and field selectors:

### Label Selectors

```shell
# Filter nodes by environment label
kubectl glance --selector environment=production

# Multiple labels (AND logic)
kubectl glance --selector app=nginx,tier=frontend

# Short form
kubectl glance -l app=myapp
```

### Field Selectors

```shell
# Filter by specific field values
kubectl glance --field-selector metadata.name=node-1

# Field selectors apply to the listed resource: nodes for kubectl glance,
# pods for kubectl glance pods
kubectl glance pods --field-selector status.phase=Running,spec.nodeName=node-1
```

### Combined Filtering

```shell
# Combine label and field selectors
kubectl glance pods --selector app=nginx --field-selector status.phase=Running -o pretty
```

## Cloud Provider Integration

Glance can fetch additional metadata from cloud providers (AWS and GCP) to enrich node information. **Cloud provider columns are hidden by default** and are shown only when explicitly enabled via flag or configuration.

### Cloud Info Display

```shell
# Default: cloud info columns are hidden
kubectl glance
# Show cloud info columns
kubectl glance --show-cloud-provider=true
# Explicitly hide cloud info columns (overriding config)
kubectl glance --show-cloud-provider=false
```

**What You Get (as columns/fields):**
- **Common** (AWS & GCP):
  - Provider (AWS/GCE)
  - Region (from standard topology labels where available)
  - Instance type (e.g., `m5.large`, `n2-standard-4`)
  - Capacity type (e.g., `ON_DEMAND`, `SPOT`, `FARGATE`, `STANDARD`)
- **AWS-specific**:
  - Node group name (EKS)
  - Fargate profile (where applicable)
- **GCP-specific**:
  - Node pool name (GKE)

### Requirements

Cloud provider credentials must be configured:

**AWS:**
- AWS credentials in `~/.aws/credentials` or environment variables
- IAM permissions: `ec2:DescribeInstances`

**GCP:**
- Application Default Credentials or service account
- Permissions: `compute.instances.get`

**Behavior:**
- Glance hides cloud columns by default (no cloud API calls made)
- Use `--show-cloud-provider=true` to show columns, or `--show-cloud-provider=false` to force them off

### Example with Cloud Info

```shell
# View with cloud provider columns (if detected)
kubectl glance -o pretty
# Force cloud columns ON
kubectl glance --show-cloud-provider=true -o pretty
# Inspect cloud-related fields from JSON
kubectl glance -o json \
  | jq '.Nodes[] | {ProviderID, Region, InstanceType, CapacityType, NodeGroup, NodePool, FargateProfile}'
```

### CLI Flags Reference

### Static View Flags

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--output` | `-o` | `pretty` | Output format: `txt`, `pretty`, `wide`, `json`, `yaml`, and for the node view `dash`, `pie`, `chart`. Unknown values are an error |
| `--no-headers` | | `false` | Print only the table rows (no title, headers, borders or totals) for `txt`, `pretty` and `wide`; node view, `pods`, `deployments` and `efficiency` |
| `--selector` | `-l` | | Label selector (e.g., `app=nginx`) |
| `--field-selector` | | | Field selector (e.g., `metadata.name=node-1`) |
| `--show-cloud-provider` | `-c` | `false` | Show cloud provider columns (AWS/GCP instance type, region, capacity type) |
| `--raw` | | `false` | Show raw Kubernetes resource values (e.g., `1500m`, `2048Mi`) |
| `--exact` | | `false` | Alias for `--raw` |
| `--show-node-version` | | *unset* (shown) | VERSION column; set `false` to hide it |
| `--show-node-age` | | `false` | Show AGE column (node creation time) |
| `--show-node-group` | | `false` | Show GROUP column (cloud node group/pool, where available) |
| `--show-gpu` | | `false` | Show GPU columns (auto-enabled when GPU nodes are detected) |
| `--gpu-resources` | | | Extra extended resource names or glob patterns to count as GPUs/accelerators (e.g. `example.com/npu,vendor.io/*`) |
| `--require-metrics` | | `false` | Node view only: fail when metrics-server is unavailable instead of showing allocation with usage as `n/a` |
| `--config` | | `~/.glance/config` | Path to the glance config file |

Standard kubectl flags are also accepted: `--context`, `--kubeconfig`,
`-n/--namespace`, `--cluster`, `--user`, `--request-timeout`, and so on.

**Static subcommands** (`kubectl glance pods`, `kubectl glance deployments`,
`kubectl glance gpus`, `kubectl glance efficiency`) accept the same flags. `pods`,
`deployments`, and `efficiency` are scoped
to `-n/--namespace` (default: your kubeconfig context's namespace), or to all
namespaces with `-A/--all-namespaces`; `gpus` covers all namespaces and applies
the selectors to nodes.

`kubectl glance pods` and `kubectl glance deployments` also have `--sort-by`
(`namespace`, the default; `name`; `cpu` and `memory`, highest first, by usage
for pods and by requests for deployments; `status`, unhealthy first).

`kubectl glance efficiency` also has `--by` (`workload`, `pod`, `namespace`; default
`workload`) and `--sort-by` (`cpu` or `memory` for the most unused first, `findings`,
`name`; default `cpu`).

The pods STATUS column shows the effective state the way `kubectl get pods` does:
`CrashLoopBackOff`, `ImagePullBackOff`, `OOMKilled`, `Terminating`, `Init:1/2`,
`Completed`, and so on, rather than just the pod phase.

### TUI Flags

`kubectl glance live` takes the same flags.

| Flag | Short | Default | Description |
|------|-------|---------|-------------|
| `--refresh` | `-r` | `2` | Refresh interval in seconds |
| `--namespace` | `-n` | context namespace | Initial namespace for the Pods/Deployments views (standard kubectl flag) |
| `--node-limit` | | `20` | Maximum number of nodes to display (0 = unlimited) |
| `--pod-limit` | | `100` | Maximum number of pods to display (0 = unlimited) |
| `--sort-by` | | `status` | Sort mode: `status`, `name`, `cpu`, `memory` |
| `--watch-cache` | | `true` | Watch nodes, pods and namespaces instead of re-listing them every refresh; `false` lists on every refresh |
| `--max-concurrent` | | `50` | Maximum parallel workers building table rows |

**Notes:**
- `--node-limit` and `--pod-limit` keep the table readable on large clusters (>100 nodes); they do not reduce API load
- Usage metrics are fetched at most every 10 seconds (metrics-server itself refreshes every 15 seconds by default)
- Sort mode can be changed dynamically in the TUI using keys `1`–`4`
- Namespace can be changed interactively using Left/Right arrow keys

## Configuration

### Environment Variables

Glance respects standard Kubernetes environment variables:

```shell
# Use specific kubeconfig
export KUBECONFIG=~/.kube/config-production
kubectl glance

# Set log level (trace, debug, info, warn, error, fatal)
# When set to debug or info, logs are written to ~/.glance/<level>-glance.log
export GLANCE_LOG_LEVEL=debug
kubectl glance
```

### Config File

Create `~/.glance/config` for persistent configuration (YAML format). This file is loaded automatically unless you point at another file with `--config <path>`. If it does not exist, Glance will create it on first write (for example, when you toggle TUI settings).

```yaml
selector: "environment=production"
output: pretty  # txt, pretty, wide, json or yaml (dash and pie for the node view)
# show-cloud-provider defaults to false when omitted
# set explicitly to true/false to control behavior
show-cloud-provider: true
show-raw: false  # raw Kubernetes values (same as --raw/--exact)
log-level: warn  # trace, debug, info, warn, error, fatal

# Cloud info caching (TUI only)
cloud-cache-ttl: 5m      # TTL for cloud provider info cache (default: 5m)
cloud-cache-disk: false  # Persist cache to ~/.glance/cloud-cache.json (default: false)

# Column visibility (TUI and static view)
# In the TUI, these are persisted when toggled with w/v/a/g keys.
# For static view (top-level kubectl glance), these control which
# columns are rendered when set explicitly. Flags override config.
#   - show-node-version: when unset, VERSION is shown by default; when
#     set to false (or passed as --show-node-version=false), the
#     VERSION column is hidden in static output.
#   - show-node-age: when true (or --show-node-age), add AGE column.
#   - show-node-group: when true (or --show-node-group), add GROUP column.
show-node-version: false
show-node-age: false
show-node-group: false
show-gpu: false           # auto-enabled when GPU nodes detected
gpu-resources: []         # extra accelerator resources/globs, e.g. ["example.com/npu"]

# TUI settings, which the TUI saves itself (see below)
show-bars: true            # progress bars
show-percentages: true
compact-mode: false        # hide the summary bar
show-raw-resources: false  # raw Kubernetes values in the TUI
sort-by: status            # status, name, cpu or memory
node-limit: 20             # 0 for unlimited
pod-limit: 100             # 0 for unlimited
```

**Cloud Cache Settings:**
- `cloud-cache-ttl`: Duration to cache AWS/GCP instance type info. Valid units: s, m, h. Example: `300s`, `5m`, `1h`
- `cloud-cache-disk`: When `true`, cache persists between sessions in `~/.glance/cloud-cache.json`

**TUI Settings:**
- The TUI starts with the display settings, sort order and limits in the config file
- Each toggle key (`b`, `%`, `c`, `r`, `u`, `w`, `v`, `a`, `g`) and sort key (`1`–`4`) saves its setting when pressed, and `s` in the settings panel saves them all; the file is created if it does not exist
- `--sort-by`, `--node-limit` and `--pod-limit` override the saved values for one run
- The TUI saves only its own settings. Flags such as `-l`, `--field-selector` and `-o` apply only to the run they are given on

### Logging

By default, glance uses `warn` level logging which minimizes terminal output. For debugging:

- Set `GLANCE_LOG_LEVEL=debug` environment variable, or
- Add `log-level: debug` to your `~/.glance/config` config file

Log files are written to:
- `~/.glance/<level>-glance.log` (preferred), or
- `/tmp/<level>-glance.log` (fallback)

Log files are only created for `trace`, `debug`, or `info` levels.

## Examples

### Common Workflows

```shell
# Quick cluster overview
kubectl glance -o pretty

# Monitor production namespace in real-time
kubectl glance tui
# Press 'p' for pods, then navigate to production namespace

# Check specific application resources
kubectl glance pods --selector app=nginx -o pretty

# Export cluster state for reporting
kubectl glance -o json > cluster-report-$(date +%Y%m%d).json


# Monitor cluster during deployment
kubectl glance tui -r 1  # 1-second refresh

# Check nodes with cloud info
kubectl glance -c --field-selector metadata.name=node-1

# Get raw values for billing/capacity planning
kubectl glance --raw -o json > capacity-report.json

# Find idle or fragmented GPU capacity
kubectl glance gpus
```

### Automation Examples

```bash
#!/bin/bash
# Alert if cluster CPU usage exceeds 80% of allocatable
# (--raw prints Kubernetes quantities such as "4", "1500m", or "109600u")

pct=$(kubectl glance --raw -o json | jq -r '
  def cores:
    if endswith("n") then (.[:-1] | tonumber) / 1e9
    elif endswith("u") then (.[:-1] | tonumber) / 1e6
    elif endswith("m") then (.[:-1] | tonumber) / 1e3
    else tonumber end;
  (.Totals.TotalUsageCPU | cores) / (.Totals.TotalAllocatableCPU | cores) * 100 | floor')
if [ "$pct" -gt 80 ]; then
  echo "ALERT: cluster CPU usage at ${pct}%"
fi
```

```bash
#!/bin/bash
# Daily capacity report

kubectl glance --raw -o json | jq '{
  date: (now | strftime("%Y-%m-%d")),
  totalNodes: (.Nodes | length),
  totalCPU: .Totals.TotalAllocatableCPU,
  usedCPU: .Totals.TotalUsageCPU,
  totalMemory: .Totals.TotalAllocatableMemory,
  usedMemory: .Totals.TotalUsageMemory,
  gpus: .Totals.GPUGroups
}' > capacity-$(date +%Y%m%d).json
```

```bash
#!/bin/bash
# Pods without a node yet (pending), from the wide plain rows: NODE is the
# second-to-last column and prints as <none> when empty

kubectl glance pods -A -o wide --no-headers | awk '$(NF-1) == "<none>" {print $1 "/" $2}'
```

## Requirements

### Cluster Requirements

- **Kubernetes**: built with client-go v0.37 (Kubernetes 1.37 libraries). Glance only reads core
  APIs (nodes, pods, deployments, metrics), so older clusters generally work; development and
  testing currently use k3s 1.35.
- **Metrics Server**: provides the usage columns. Without it, the node view (`kubectl glance`)
  prints a warning and shows requests, limits and capacity with usage as `n/a`
  (pass `--require-metrics` to fail instead). `kubectl glance gpus`, `pods`, and `deployments`
  also work without it, as does the TUI (usage shows as `n/a`; in `-o json`, pod usage is 0).
  `kubectl glance efficiency` requires it.
  - Install: `kubectl apply -f https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml`
  - Or see the Kubernetes [metrics-server project] or your cloud provider's documentation for managed metrics add-ons

### Client Requirements

- **kubectl**: 1.12 or higher
- **Go**: 1.26 or higher (for building from source)
- **Terminal**: Supports ANSI colors (for pretty output and the TUI)

### Permissions

Required RBAC permissions:

```yaml
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: glance-viewer
rules:
- apiGroups: [""]
  resources: ["nodes", "pods", "namespaces"]
  verbs: ["get", "list", "watch"]  # watch: the TUI's cache; without it, the TUI lists every refresh
- apiGroups: ["apps"]
  resources: ["deployments"]
  verbs: ["get", "list"]
- apiGroups: ["metrics.k8s.io"]
  resources: ["nodes", "pods"]
  verbs: ["get", "list"]
```

## Performance and Scaling

### How the TUI stays cheap on large clusters

- **Watch cache** (`--watch-cache`, on by default): the TUI lists nodes, pods and
  namespaces once at startup ("Syncing nodes, pods and namespaces...") and then follows
  changes over watches. Before v0.4.3 every refresh (every 2 seconds by default) re-listed
  every pod in the cluster. Cached objects drop fields glance never reads (managed fields,
  `last-applied-configuration`, container env, command and probes, volumes, node image
  lists) to keep memory down.
- **Metrics at most every 10 seconds**: the metrics API cannot be watched, so node and pod
  metrics are polled, but no more often than metrics-server produces new numbers.
- **Fallbacks**: if the cache cannot sync within 2 minutes, or your RBAC allows `list` but
  not `watch`, glance prints a warning and lists on every refresh, as before.
- **Static commands** (`kubectl glance`, `pods`, `deployments`, `gpus`) run once, so they
  list once: nodes, all non-terminated pods, and metrics, each in a single call served from
  the API server's watch cache (`resourceVersion=0`).

- **Per-refresh work only for what is shown**: pods are read straight from the cache
  without copying, each pod's effective requests and limits are computed once per pod
  version rather than every refresh, and the Pods view formats only the rows it displays.

Measured with `make scale-up NODES=1000 PODS_PER_NODE=20` (KWOK on k3s; 1,000 nodes,
18,200 pods), the TUI's Nodes view, 60 seconds at the default 2-second refresh:

| | v0.4.2 | v0.4.3 |
|---|---|---|
| glance CPU time | 14.8 s | 2.0 s |
| glance memory (RSS) | 498 MiB | 281 MiB |
| Pod lists sent to the API server | 31 | 1 |
| Node lists sent to the API server | 33 | 2 |

The static commands list once, so their cost is one pod list: about 0.6-0.9 s and
300-400 MiB peak at that size, mostly reading and decoding the response (the same as
`kubectl get pods -A`).

### Testing at scale locally

`hack/scale-test.sh` (or `make scale-up` / `make scale-down`) simulates a large cluster
with [KWOK](https://kwok.sigs.k8s.io) in your current kube context: it installs the KWOK
controller if needed and creates fake nodes (5% with 8 GPUs) and Deployments whose pods
KWOK marks Running. No containers run, so thousands of nodes fit on a laptop; usage
metrics stay empty for fake nodes. Everything it creates is labeled
`glance-scale-test=true`, and `scale-down` deletes exactly that.

**Use a throwaway cluster.** k3s keeps its data in a SQLite file that does not shrink
when objects are deleted: 1,000 nodes and 18,000 pods grew it by about 2 GB, and
`scale-down` does not give that back. On a small disk this can stop the cluster from
working hours later.

```shell
colima start -p glance-scale --kubernetes --memory 8 --disk 40   # throwaway cluster
make scale-up NODES=1000 PODS_PER_NODE=20   # ~18k pods
kubectl glance tui
colima delete -p glance-scale               # or "make scale-down" to keep the cluster
make bench                                  # per-refresh benchmarks, no cluster needed
```

`make bench` times fetching and drawing each TUI view for a synthetic cluster of 1,000
nodes and 30,000 pods. `make test` includes `TestTUIRefreshAPICalls`, which fails if the
API calls a view makes per refresh change.

### Large Cluster Detection

Glance automatically detects large clusters (>100 nodes) and warns about performance considerations:

```shell
# For clusters with 100+ nodes, glance logs a warning:
WARN Large cluster detected (150 nodes). Showing at most 20 nodes (--node-limit);
raise it with --node-limit or in the settings panel ([?]).
```

### Tuning for Large Clusters

```shell
# Increase display limits for larger terminals
kubectl glance tui --node-limit=50 --pod-limit=200

# Re-list on every refresh instead of watching (e.g. to compare, or behind
# proxies that break long-lived watch connections)
kubectl glance tui --watch-cache=false

# Sort by specific criteria to focus on problem areas
kubectl glance tui --sort-by=cpu  # Show highest CPU usage first
```

In the TUI, the summary/status bars will show how many nodes/pods are being displayed
(e.g., "Viewing Nodes: 20/150") so it’s clear when limits are applied on large clusters.

## Development

### Building

```shell
# Build binary
make build

# Run tests
make test

# Run linter
make lint

# Format code
make fmt

# Check everything
make check
```

### Project Structure

```
glance/
├── cmd/                 # Main application entry point
├── pkg/
│   ├── cmd/            # CLI wiring and views
│   │   ├── glance.go   # Root command and static node view
│   │   ├── pods.go     # Static pods and deployments commands
│   │   ├── gpus.go     # Static gpus command and GPU report rendering
│   │   ├── efficiency.go  # Efficiency command and report rendering
│   │   ├── tui.go      # TUI command (also answers to "live"), setup and event loop
│   │   ├── tui_*.go    # TUI state, keys, drawing, settings panel, and one file per view
│   │   ├── stats.go    # Shared pod/deployment aggregation (static + TUI)
│   │   ├── render.go   # Output formatting
│   │   ├── format.go   # CPU and memory formatting shared by the static views and the TUI
│   │   ├── watch.go    # clusterLister: informer cache (TUI) and direct API lister
│   │   ├── metrics_cache.go  # TUI metrics, fetched at most every 10s
│   │   ├── podstatus.go      # kubectl-style pod STATUS
│   │   └── types.go    # Thin aliases over core types, shared constants
│   ├── core/           # Core domain types and aggregation (UI-agnostic)
│   │   ├── types.go    # NodeStats, Totals, Snapshot, etc.
│   │   ├── aggregate_nodes.go  # ComputeNodeSnapshot and helpers
│   │   ├── accelerators.go     # GPU/accelerator detection, pod requests, GPU models
│   │   ├── efficiency.go       # BuildEfficiencyReport (usage vs requests, findings)
│   │   └── gpu_report.go       # BuildGPUReport (pools, pending pods, findings)
│   ├── cloud/          # Cloud provider integration + caching
│   │   ├── aws.go      # AWS metadata provider
│   │   ├── gce.go      # GCP metadata provider
│   │   ├── cache.go    # Cloud metadata cache with TTL/disk support
│   │   ├── provider.go # Provider registry and lookup
│   │   └── types.go    # Provider-agnostic Metadata type
│   └── util/           # Utility functions (logging, helpers)
├── hack/scale-test.sh  # KWOK large-cluster simulation (make scale-up / scale-down)
├── plugins/krew/       # Krew plugin manifest
└── version/            # Version information
```

### Testing

```shell
# Run all tests
go test ./...

# Run with coverage
go test -cover ./...

# Run specific test
go test ./pkg/cmd -run TUI
```

### Contributing

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Add tests
5. Run `make check`
6. Submit a pull request

### Releasing

Releases are cut from `main` by pushing a semver tag; GitLab CI does the rest.
`AGENTS.md` has the full checklist.

#### Before tagging

1. Make sure `CHANGELOG.md` and `README.md` are up to date for everything in
   the release:
   - Move `[Unreleased]` entries into a new `## [X.Y.Z] - YYYY-MM-DD` section
     and leave an empty `[Unreleased]` section at the top.
   - Check the README sections the release touches: commands, the flags
     reference, keyboard shortcuts, config example, and requirements.
2. Update `version/version.go` to `X.Y.Z`.
3. Run `make check`.

#### Tag and push

```shell
git commit -am "chore: bump version to X.Y.Z"
git push origin main
git tag vX.Y.Z && git push origin vX.Y.Z
```

The CI pipeline then:
1. Runs lint and tests
2. Builds binaries for all platforms (darwin/linux amd64/arm64, windows amd64)
3. Creates `.tar.gz` archives with SHA256 checksums
4. Creates a GitLab Release with downloadable artifacts
5. Creates the GitHub release and attaches the archives and `checksums.txt`
6. Updates `plugins/krew/glance.yaml` on `main` with the new version, checksums, and
   GitHub release asset URLs
7. Mirrors the tag and `main` to GitHub, where the krew-release-bot workflow
   waits for the manifest, the GitHub release and its assets, then opens a PR in
   [kubernetes-sigs/krew-index](https://github.com/kubernetes-sigs/krew-index)

#### Download statistics

Krew has no telemetry; `kubectl krew install` and `upgrade` just download the archive
named in the manifest. Since v0.4.2 those are GitHub release assets, so GitHub's
per-asset download counts approximate krew installs and upgrades (plus manual
downloads and a few CI checks per release):

```shell
gh api repos/DavidXArnold/glance/releases \
  --jq '.[] | [.tag_name, ([.assets[] | select(.name | endswith(".tar.gz")) | .download_count] | add // 0)] | @tsv'
```

If the krew bot times out, re-run the `krew-release-bot` workflow on GitHub
with the release tag selected as the ref.

#### Release Artifacts

| Platform | Archive |
|----------|---------|
| macOS Intel | `kubectl-glance-VERSION-darwin-amd64.tar.gz` |
| macOS Apple Silicon | `kubectl-glance-VERSION-darwin-arm64.tar.gz` |
| Linux x86_64 | `kubectl-glance-VERSION-linux-amd64.tar.gz` |
| Linux ARM64 | `kubectl-glance-VERSION-linux-arm64.tar.gz` |
| Windows x86_64 | `kubectl-glance-VERSION-windows-amd64.tar.gz` |

#### Makefile Targets

| Target | Description |
|--------|-------------|
| `make build-all` | Build binaries for all platforms |
| `make archive-all` | Create archives (depends on build-all) |
| `make checksums` | Generate SHA256 checksums (depends on archive-all) |
| `make krew-plugin` | Update krew manifest with checksums (depends on checksums) |
| `make release` | Local release build (build → archive → checksum → manifest); CI does this on tags |
| `make krew-validate` | Test krew manifest locally |
| `make krew-reset` | Reset krew manifest to git version |
| `make clean` | Remove build artifacts |

## License

Apache License 2.0 - See [LICENSE](LICENSE) for details.

## Support

- **Issues**: https://gitlab.com/davidxarnold/glance/-/issues
- **Repository**: https://gitlab.com/davidxarnold/glance

## Acknowledgments

Built with:
- [Cobra](https://github.com/spf13/cobra) - CLI framework
- [component-helpers](https://github.com/kubernetes/component-helpers) - Scheduler-accurate pod resource requests
- [termui](https://github.com/gizak/termui) - Terminal UI components
- [go-pretty](https://github.com/jedib0t/go-pretty) - Table rendering
- [client-go](https://github.com/kubernetes/client-go) - Kubernetes API client