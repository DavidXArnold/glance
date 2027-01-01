# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).


## [Unreleased]

## [0.6.1] - 2027-01-01

### Fixed
- The TUI no longer saves command-line flags to the config file. Changing any TUI setting wrote the value of every flag to `~/.glance/config`, so a `-l`, `--field-selector` or `-o` given to one TUI session became the default for every later glance command, the TUI included. The TUI now saves only its own settings, leaves the rest of the file as it is, and no longer rewrites a config file it cannot parse. If a selector or output format you meant for one session is in your config file, delete it.
- The TUI starts with its saved progress bar, percentage, compact, raw, sort order and node and pod limit settings. It saved them but always started with the defaults. `--sort-by`, `--node-limit` and `--pod-limit` override the saved values for one run.
- `--no-headers` prints every cell as a single field, so `awk` finds each column at the same position in every row. Ratios print without spaces (`250m/1.0`), status icons are left out (`Ready`), empty cells print as `<none>` (the GPU column printed `—`), usage without metrics prints as `<unknown>` as in `kubectl top`, and other words are joined with hyphens (`cpu-no-request,mem-no-request`).
- `pods -o json` and `-o yaml` give the usage of a pod without metrics as `null` instead of `0`, as the tables show `n/a`.
- PageUp and PageDown in the TUI settings panel move a whole page. They stopped one setting short, and PageDown never reached the last setting.
- The TUI's key menu shows its second line (the sort keys, settings and quit), which was cut off.

## [0.6.0] - 2026-12-29

### Added
- `-o yaml` for every static view (the node view, `pods`, `deployments`, `gpus`, and `efficiency`), with the same field names as `-o json` (#45).
- `-o wide` shows every optional column without separate flags. For nodes it adds VERSION, AGE, GROUP, the GPU columns, and PROVIDER, REGION, INSTANCE TYPE and CAPACITY, read from the node's provider ID and labels rather than a cloud API. For pods it adds the GPU column, QOS, NODE and AGE, and for deployments the GPU column and AGE (#45).
- `--no-headers` prints only the table rows, without title, headers, borders or totals, as plain space-aligned columns with `<none>` for empty cells, like kubectl. It works on the node view, `pods`, `deployments`, and `efficiency` (#45).
- `kubectl glance pods` and `kubectl glance deployments` accept `--sort-by`: `namespace` (the default), `name`, `cpu` or `memory` (highest first: usage for pods, requests for deployments), or `status` (unhealthy first) (#45).
- The pods JSON includes each pod's `Node`, `QOSClass`, and `CreationTime`, deployments include `CreationTime`, and the node view's JSON includes `ProviderID` and the node group, region, instance type, and capacity type from node labels.

### Changed
- `kubectl glance live` is now `kubectl glance tui`. `live` still works, with the same flags, and prints a one-line reminder that the command is now `tui`; the `live` name will be deprecated in a future release (#43).
- Node view errors say which request failed, such as `failed to list pods: ...` or `failed to get node metrics: ...`, instead of passing on the bare API error.
- An unknown `-o` or `--sort-by` value is an error, reported before glance contacts the cluster; glance used to fall back to a table silently. `-o` is no longer case-sensitive. `pods`, `deployments`, `gpus`, and `efficiency` reject `dash`, `pie`, and `chart`, which only rendered as tables there, and `pods`, `deployments`, and `gpus` reject extra arguments.

### Fixed
- The static node view's `--show-node-group` column shows the node group or pool from node labels (EKS, GKE, AKS, kops), as the TUI does; it was empty unless `--show-cloud-provider` fetched cloud metadata.
- Nodes whose provider ID has no `provider://` prefix no longer crash the TUI at startup or the static view with `--show-cloud-provider`.
- ←/→ in the TUI's settings panel change the node and pod limits; they did nothing (#43).
- Closing the TUI's settings panel, by saving with `s`, with `Esc`, or by confirming a discard, redraws the screen at once. The panel stayed on screen, and saved settings did not show, until the next refresh (#43).
- Resizing the terminal while the settings panel is open redraws the whole screen at the new size, not just the panel (#43).
- TUI rows no longer keep a color or the selection highlight from the previous layout: after toggling progress bars in the Namespaces view, for example, a bar row could stay highlighted next to the selected namespace (#43).

### Security
- Updated `golang.org/x/net` to v0.65.0 and `golang.org/x/crypto` to v0.62.0, along with the other `golang.org/x` modules they require. glance doesn't use the code behind the old versions' advisories (GO-2026-6860, GO-2026-6866, GO-2026-5932), but vulnerability scanners that read the module versions recorded in the binary reported them.
- Building from source now uses Go 1.26.12 or later when Go is allowed to switch toolchains (the default), which brings the `net/http` and `mime/multipart` fixes in Go 1.26.11 and 1.26.12 (GO-2026-6859, GO-2026-7037, GO-2026-7039, GO-2026-7049, GO-2026-7051, GO-2026-7052). Release binaries were already built with Go 1.26.12.

## [0.5.1] - 2026-12-11

### Fixed
- The header now shows the cluster you are querying when you pass `--context`, `--cluster`, or `--kubeconfig`. Static views and live mode previously could show the kubeconfig's current context instead.
- The node view's totals row no longer uppercases units: `531m` was shown as `531M` and `746Mi` as `746MI`.
- The totals row of `-o txt` is right-aligned with its columns.
- Long API server host names (such as EKS endpoints) and context names no longer break the summary box's border.
- Pods, namespaces, and nodes without metrics show usage as `n/a` instead of `0` in `kubectl glance pods` and live mode, and are left out of the live summary averages.
- Live mode's Deployments view respects the raw values toggle (`r`), and its summary bar no longer shows 0% usage.
- The `dash` and `pie` outputs show CPU usage; they repeated the CPU limit instead.

## [0.5.0] - 2026-12-10

### Added
- `kubectl glance efficiency` (alias `eff`) compares CPU and memory usage with requests per workload, pod, or namespace (`--by`), most unused first (`--sort-by`), and flags over-provisioned and under-provisioned workloads, containers near their limits, and missing requests. Supports `-A`, selectors, and `-o txt|pretty|json` (#44).
- Live mode: `e` switches the Namespaces, Pods, and Deployments views to the same efficiency comparison (#44).

### Fixed
- Live mode's summary bar no longer shows 0% CPU and memory for the GPUs view, which does not report usage.
- The large-cluster test docs and `hack/scale-test.sh` now warn that k3s's datastore keeps the space (about 2 GB for 18,000 pods) after `make scale-down`, and recommend a throwaway cluster.

## [0.4.3] - 2026-11-15

### Added
- `kubectl glance live --watch-cache` (on by default) and `--watch-cache=false` to opt out.
- `hack/scale-test.sh` and `make scale-up` / `make scale-down` to simulate a large cluster locally with KWOK, and `make bench` for live mode's per-refresh benchmarks.

### Changed
- Live mode no longer re-lists every pod in the cluster on each refresh (every 2 seconds by default). It lists nodes, pods and namespaces once at startup and then follows changes over watches; on a synthetic 1,000-node, 30,000-pod cluster this cuts the per-refresh pod-list cost from ~200 ms and a ~16 MiB response to ~11 ms with no API call. If the cache cannot sync within 2 minutes, or watch is not permitted, live mode warns and lists on every refresh as before (#41).
- Live mode fetches node and pod metrics at most every 10 seconds instead of every refresh; metrics-server only produces new numbers every 15 seconds by default.
- Live mode's per-refresh work is cheaper on large clusters: pods are read from the cache without copying, each pod's effective requests and limits are computed once per pod version, and the Pods view formats only the rows it shows. Measured on a simulated 1,000-node, 18,200-pod cluster (Nodes view, 60 s): glance CPU 14.8 s → 2.0 s, memory 498 → 281 MiB, pod lists sent to the API server 31 → 1.
- The static node view reads nodes and pods from the API server's watch cache (`resourceVersion=0`), like the other static commands.
- Ctrl-C and SIGTERM cancel in-flight API requests, so the static commands no longer hang on a slow or unreachable API server; `--request-timeout` is honored (#39).
- `--max-concurrent` help text now says what it does: the number of parallel workers building table rows (it never limited API requests).

### Fixed
- Live mode exited at startup without metrics-server; it now shows capacity and allocation with usage as 0, as the README already said.
- The live summary bar showed CPU usage as `2%%`.

### Removed
- Unused code: the never-set `pods` option's per-pod metrics path (`getPodsInfo`) and the `KubernetesConfigFlags` global (#41).

## [0.4.2] - 2026-11-14

### Added
- `-A/--all-namespaces` for `kubectl glance pods` and `kubectl glance deployments`, matching kubectl; previously these could only show one namespace (#35).
- `--require-metrics` flag for the node view to keep the old strict behavior of failing when metrics-server is unavailable (#42).
- Release archives and `checksums.txt` are attached to the GitHub release, and the krew manifest downloads from there, so GitHub's per-asset download counts track krew installs and upgrades. See "Download statistics" in the README.

### Changed
- The node view (`kubectl glance`) no longer fails without metrics-server: it prints a warning and shows requests, limits and capacity with usage as `n/a`. JSON reports `TotalUsageCPU`/`TotalUsageMemory` as `null` in that case. A metrics-server that is installed but not ready (`ServiceUnavailable`) is treated the same way (#42).
- Pod STATUS shows the effective state like `kubectl get pods` (`CrashLoopBackOff`, `ImagePullBackOff`, `OOMKilled`, `Terminating`, `Init:1/2`, `Completed`, ...) instead of the phase, in the static pods view and the live Pods view. Unhealthy pods now sort first under status sort (#38).
- CI lint: `.golangci.yml` migrated to the golangci-lint v2 schema so its settings actually apply; fixed the resulting findings and tuned thresholds that flag existing code awaiting the `live.go` split (#43) (#46).

### Fixed
- Live settings panel (`?`): the selected setting no longer scrolls out of view. The panel fits the terminal, keeps its header row visible, and shows the selected setting's position (#50).
- Live settings panel checkboxes and filter values showed as `[✓` / `[none` because the closing bracket was dropped.
- Deployment CPU requests and limits were rounded up to whole cores before multiplying by replicas (a 100m request showed as `1.0`).
- `--show-cloud-provider` help text claimed the flag is enabled by default and repeated the flag name; it is off by default (#37).
- `-o dash` and `-o pie` no longer crash on nodes without usage metrics.
- Krew release automation also waits for the GitHub release to exist before running the krew bot, which previously failed with `404` when the release was created a few seconds after the manifest update.

## [0.4.1] - 2026-11-14

### Added
- `-l` shorthand for `--selector`, matching kubectl (the README already used it).
- `--config <path>` flag to load a config file other than `~/.glance/config`.

### Changed
- Live mode's large-cluster warning no longer suggests a `--watch` mode that does not exist; it points to `--node-limit` and the settings panel instead.
- `kubectl glance live --help` lists the GPUs view and describes the default namespace correctly (the kubeconfig context's namespace).
- README brought up to date: removed the nonexistent `-p/--pods`, `-N`, `+/-` keys and `KUBECTL_NAMESPACE`; documented `--raw`, `--config`, the GPUs view, and metrics-server requirements per command; fixed the JSON/jq examples and automation scripts; replaced stale example output; refreshed the release process, project structure, and flag/key tables.

## [0.4.0] - 2026-11-14

### Added
- `kubectl glance gpus` command (aliases `gpu`, `accelerators`) for finding wasted GPUs: free devices and the largest free block per GPU model and type, per-node GPU and non-GPU pod counts, pending GPU pods and whether they fit, and findings for idle GPU nodes, fragmentation, insufficient capacity, and free GPUs on cordoned or NotReady nodes. Supports `-o txt|pretty|json` (#49).
- Live mode **GPUs** view (`G` key) with the same pools, nodes, pending pods, and findings (#49).

### Fixed
- Krew release automation waits up to 45 minutes (was 15) for the manifest update, so slow release pipelines no longer need a manual re-run.

## [0.3.3] - 2026-11-14

### Added
- GPU MODEL column in node views (static and live) when GPU columns are shown, read from `nvidia.com/gpu.product` (NVIDIA GPU Feature Discovery), `cloud.google.com/gke-accelerator` (GKE), or `karpenter.k8s.aws/instance-gpu-name` (Karpenter) node labels (#48).
- The `-o pretty` cluster summary breaks GPU allocation down by model and accelerator type, including free devices (#48).
- `--gpu-resources` flag and `gpu-resources` config key to count additional device-plugin resources (names or glob patterns) as accelerators (#47).
- JSON output includes per-type accelerator counts (`Accelerators`), the node's `GPUModel`/`GPUMemoryMiB`, and cluster `GPUGroups`.

### Fixed
- More accelerator types are now counted as GPUs instead of showing 0: NVIDIA MIG slices (`nvidia.com/mig-*`), shared GPUs (`nvidia.com/gpu.shared`), Intel (`gpu.intel.com/i915`, `gpu.intel.com/xe`), AWS Neuron, Habana Gaudi, and Google TPU (#47).
- Nodes exposing several accelerator types (e.g. full GPUs and MIG slices) show counts per type instead of one summed number that mixed units (#47).
- CPU totals of 100 cores or more were displayed as bytes (e.g. `128B`) in the static summary, footers, and capacity sections; CPU and memory are now formatted by type rather than guessed from magnitude.
- Resource requests and limits now follow the scheduler's rules: init containers, restartable sidecar containers, pod overhead, and pod-level resources are included, so CPU, memory, and GPU allocation match `kubectl describe node` (#34).

## [0.3.2] - 2026-10-25

### Fixed
- Pod CPU/memory usage is now matched by namespace and name, so same-named pods in different namespaces (e.g. StatefulSet replicas such as `redis-0`) no longer show each other's usage (#32).
- `--field-selector` is now sent to the API server as a field selector instead of being parsed as part of the label selector. Previously combining it with `--selector` failed with a parse error, and using it alone with `glance pods`/`glance deployments` silently returned no results (#33).
- Errors are printed once instead of twice (#36).
- Krew release automation now triggers on tag push again, so krew-index PRs are opened automatically for new releases instead of timing out.

## [0.3.1] - 2026-10-21

### Changed
- Minimum Go version for building from source is now 1.26 (Go 1.25 is no longer supported upstream); builds use the Go 1.26.10 toolchain.
- Updated Kubernetes client libraries from v0.31 to v0.37 and refreshed cobra, viper, go-pretty, logrus, and the AWS/GCP SDKs.
- CI lint now uses golangci-lint v2.14.0.

### Removed
- Removed the legacy in-tree GCP auth plugin import; GKE clusters authenticate via `gke-gcloud-auth-plugin` as configured in kubeconfig.

### Security
- Fixed 12 vulnerabilities reachable from glance reported by `govulncheck` by upgrading `golang.org/x/net`, `golang.org/x/text`, `google.golang.org/grpc`, `go.opentelemetry.io/otel`, and `github.com/go-viper/mapstructure/v2` (#40).

## [0.3.0] - 2026-03-01

### Added
- GPU resource support across all views (issue #28):
  - Recognises `nvidia.com/gpu`, `amd.com/gpu`, and any `*/gpu` extended resources.
  - Static node view (`kubectl glance`): GPU UTILIZATION column in pretty output, GPU REQ/ALLOC in text output, GPU in cluster summary box.
  - Static pods view (`kubectl glance pods`): GPU REQ/LIMIT column.
  - Static deployments view (`kubectl glance deployments`): GPU REQ/LIMIT column (multiplied by replica count).
  - Live TUI: GPU REQ/ALLOC column in Nodes view, GPU REQ/LIMIT in Namespaces/Pods/Deployments views.
  - `--show-gpu` flag (auto-enabled when GPU nodes are detected in static view).
  - `[u]` key toggle and settings modal entry for GPU columns in live view.
  - JSON output automatically includes GPU fields via `omitempty` on core types.
- Unit tests for GPU aggregation: `TestComputeNodeSnapshot_GPUResources`, `TestComputeNodeSnapshot_NoGPU`, `TestIsGPUResource`.

### Changed
- Refactored `ComputeNodeSnapshot` into smaller helpers (`populateNodeResources`, `aggregatePodResources`, `applyNodeMetrics`, `accumulateTotals`) to reduce cyclomatic complexity.
- Extracted `processNamespacePods` from `fetchNamespaceData` to reduce cyclomatic complexity.

## [0.2.6] - 2026-01-27

### Added
- Static `kubectl glance pods` and `kubectl glance deployments` commands that mirror the live pods/deployments views but run once and exit.
- Shared aggregation helpers in `pkg/cmd/stats.go` reused by both live and static paths to keep metrics and formatting consistent.

### Fixed
- Resynchronized version constants and git tags by bumping `version/version.go` to 0.2.6 so the next release matches the latest published tags.

## [0.2.5] - 2026-01-27

Tagged `v0.2.5`; the binary reports version 0.2.4 because `version/version.go` was not bumped.

### Changed
- Documented Krew release flow and added GitHub krew-release-bot workflow for automated krew-index PRs.

## [0.2.3] - 2026-01-27

### Added
- Support for standard kubectl configuration flags on all commands via embedded `genericclioptions.ConfigFlags` (e.g., `--context`, `--cluster`, `--user`, `--kubeconfig`, `--namespace`).
- Configurable node column visibility for static output (`kubectl glance`) and live view using `--show-node-version`, `--show-node-age`, and `--show-node-group` flags plus matching config keys.

### Changed
- REST config is now resolved lazily in command execution so kubectl-style flags and kubeconfig context are fully honored for both static and live commands.
- Live view initial namespace is derived from the active kubeconfig context/namespace instead of always defaulting to "all namespaces".
- Clarified the `--cluster` flag help text to note it is rarely needed and that `--context` is usually preferred.
- Refactored pretty and text renderers to share helpers, reducing code duplication and cyclomatic complexity while preserving existing output formats.

### Fixed
- Correctly populate node creation time in aggregated snapshots so AGE columns render values when enabled.
- Ensure extension-less config files (e.g., `~/.glance/config`) are treated as YAML and honored on first run for both static and live commands.
- Resolved remaining lint issues in `pkg/cmd/glance.go` and `pkg/cmd/render.go` (ineffectual assignments, long lines, and duplication) without changing user-visible behavior.

## [0.2.2] - 2026-01-03

### Added
- Core aggregation layer in `pkg/core` with canonical `NodeStats`, `Totals`, and `Snapshot` types plus `ComputeNodeSnapshot` for shared node/pod/metrics aggregation.
- Unit tests for core aggregation and cloud caching behavior (`pkg/core/aggregate_nodes_test.go`, `pkg/cloud/cache_test.go`).
- Live view cluster summary now shows kubeconfig context, cloud provider, and cluster name alongside CPU/memory stats.
- Static and text table views include `glance   context: ...   cloud: ...   cluster: ...` style headers derived from kubeconfig and provider IDs.

### Changed
- Centralized AWS/GCE cloud metadata fetching behind a shared `cloud` package and `cloud.Cache` used by both static and live paths.
- Static (`kubectl glance`) and live (`kubectl glance live`) code paths now rely on `core.ComputeNodeSnapshot` instead of duplicating aggregation logic.
- Improved logging around cloud provider failures with structured fields (node, provider, provider ID, instance key).
- `--show-cloud-provider` now defaults to **disabled**; cloud columns are shown only when explicitly enabled via flag or config.
- Updated README to reflect new project structure (`pkg/core`, `pkg/cloud`), live-view key bindings (sort keys 1–4, `w` for cloud info), and current JSON snapshot structure.

### Fixed
- Staticcheck warning in `pkg/cloud/gce.go` by simplifying the deferred client close handling.
- Ensured "<cluster>: No Nodes found" is printed to stderr as well as logged, even when `GLANCE_LOG_LEVEL=debug` directs logs to a file.
- Fixed `--show-cloud-provider=false` not being honored when cloud providers are detected by removing auto-enable behavior.

## [0.2.1] - 2025-12-30

### Added
- Documentation updates for release process and changelog maintenance
- Expanded README with CLI flag reference and live view keyboard controls
- Improved error messages and log output for cloud provider detection

### Changed
- Minor polish to static and live output formatting for consistency
- Updated default config comments for clarity

### Fixed
- Resolved whitespace lint errors in test files
- Fixed panic on cloud info toggle with malformed provider IDs
- Fixed progress bars appearing on metadata columns in live view

## [0.2.0] - 2025-12-29

### Added
- Cloud info caching with TTL (default: 5 minutes) for improved performance in live view
- Disk-based cache persistence option (`cloud-cache-disk: true` in config)
- Column visibility persistence: toggle states automatically saved to config file
- Config options: `cloud-cache-ttl`, `cloud-cache-disk`, `show-node-version`, `show-node-age`
- Cache stored in `~/.glance/cloud-cache.json` when disk persistence enabled
- New live view column toggles: version (`v` key), age (`a` key), and cloud info (`i` key)
- Dynamic limit controls: `+/-` keys to adjust node/pod limits by 10, `l` key to cycle presets (20/50/100/500/1000)
- Limit display in status bar showing "X/Y nodes" or "X/Y pods" for better visibility
- Async cloud info retrieval for non-blocking performance in live mode

### Changed
- **BREAKING: Default live view changed from Pods to Nodes** for better initial cluster overview
- Default `maxConcurrent` increased from 50 to 100 for better performance on large clusters
- Cloud provider instance type lookups now cached with configurable TTL to reduce API calls
- Column visibility changes automatically persisted to config file (requires `~/.glance` to exist)
- Progress bars now only appear on resource columns, not metadata columns (version, age, cloud info)
- Refactored `fetchNodeData` function for reduced cyclomatic complexity with extracted helper functions
- Improved code quality: replaced if-else chains with tagged switch statements for better performance

### Fixed
- Panic when toggling cloud info with invalid provider IDs (added index bounds checking)
- Progress bars incorrectly appearing on version, age, and cloud provider columns
- Cloud info now properly validates provider ID format before parsing
- Whitespace lint error in test file (removed unnecessary trailing newline)

## [0.1.20] - 2025-12-29

### Fixed
- AWS API error handling to prevent panic with improved error unwrapping using `errors.As()`

## [0.1.19] - 2025-12-29

### Added
- Comprehensive live view enhancements
- Namespace navigation with up/down arrow keys and Enter to select in Namespaces view
- Standardized CPU/memory formatting to ratio display (e.g., "10.2 / 17" for cores, "44.7Gi / 66Gi" for memory)
- Raw resource toggle (`r` key) with 'Raw Data' label to show Kubernetes native values
- Expanded column headers: "CPU REQUESTS/LIMITS" format for better clarity
- `--namespace` / `-N` flag for initial namespace selection in live view
- Display current namespace in summary bar with `[←→]` toggle hints
- Glance logo added to README

### Changed
- **Default view changed from Pods to Nodes** for live mode
- `--cloud-info` flag renamed to `--show-cloud-provider` (default: `true`, backwards compatible)
- Column headers consolidated to ratio format for consistency

### Fixed
- Deployment view colors: removed misleading red coloring at 100% ready replicas by clearing row styles

## [0.1.18] - 2025-12-28

### Added
- Configurable logging with `GLANCE_LOG_LEVEL` environment variable
- `log-level` config file option supporting trace, debug, info, warn (default), error, fatal
- Log file output to `~/.glance/<level>-glance.log` for debug/info/trace levels

### Fixed
- Node status display: now correctly shows "Ready" for ready nodes (was showing raw status)
- Dynamic terminal width detection (60-120 char bounds) for better display scaling
- Cluster info moved from INFO logs to summary display box for cleaner output
- Removed noisy INFO/debug log statements from terminal output

### Changed
- Cluster metadata (host, version) now displayed in summary box instead of logs
- Default log level is `warn` for minimal terminal clutter

## [0.1.17] - 2025-12-28

### Fixed
- CI YAML parsing issues in GitLab pipeline configuration
- Multiple releases to stabilize CI automation

## [0.1.16] - 2025-12-27

### Added
- Live view performance optimizations for large clusters (>100 nodes)
- Parallel API fetching with errgroup pattern
- Watch cache optimization with `resourceVersion="0"` for faster API responses
- Batch pod fetching to eliminate N+1 query problem
- Node/pod limits with smart defaults (`--node-limit`, `--pod-limit`)
- Large cluster detection (>100 nodes) with warning and recommendations
- Sorting modes: `--sort-by` flag (status, name, cpu, memory)
- Press `s` key to cycle through sort modes in live UI
- Informer-based watch mode in `watch.go` for real-time updates (new file, 288 lines)
- New types for parallel processing: `nsRowData`, `podRowData`, `nodeRowData`
- `SummaryStats` type for aggregate display

### Changed
- Small clusters (<20 nodes): No noticeable performance change
- Medium clusters (20-100 nodes): 2-3x faster startup with parallel fetching
- Large clusters (>100 nodes): 5-10x faster with watch cache + batch fetching
- Very large clusters (500+ nodes): Use watch mode for real-time updates without polling overhead

## [0.1.15] and earlier

### Added
- Initial release with static and live monitoring modes
- Multiple output formats (text, pretty, JSON, dashboard, pie, chart)
- Cloud provider integration (AWS EC2, GCP Compute)
- Resource metrics from metrics-server
- Interactive TUI with keyboard navigation
- Progress bars and visual indicators
- Namespace, pod, node, and deployment views

---

## Release Process

**When creating a new release:**

1. Update `version/version.go` with new version number
2. Update this `CHANGELOG.md` file:
   - Move items from `[Unreleased]` to new version section
   - Add release date
   - Create new empty `[Unreleased]` section at top
   - Add a comparison link for the new version at the bottom of this file
   - Check entries are in the right section after any rebase or merge
3. Update `README.md` for every user-visible change in the release (commands,
   flags reference, keyboard shortcuts, config example, requirements)
4. Commit changes: `git commit -m "chore: bump version to X.Y.Z"`
5. Create and push tag: `git tag vX.Y.Z && git push origin main && git push origin vX.Y.Z`
6. CI automatically builds, creates the release, updates the Krew manifest, and opens the krew-index PR

**Version naming:**
- **Patch** (0.1.X): Bug fixes, minor improvements
- **Minor** (0.X.0): New features, non-breaking changes
- **Major** (X.0.0): Breaking changes, major refactors

**Changelog categories:**
- **Added**: New features
- **Changed**: Changes to existing functionality
- **Deprecated**: Soon-to-be removed features
- **Removed**: Removed features
- **Fixed**: Bug fixes
- **Security**: Security fixes

[Unreleased]: https://gitlab.com/davidxarnold/glance/-/compare/v0.6.1...main
[0.6.1]: https://gitlab.com/davidxarnold/glance/-/compare/v0.6.0...v0.6.1
[0.6.0]: https://gitlab.com/davidxarnold/glance/-/compare/v0.5.1...v0.6.0
[0.5.1]: https://gitlab.com/davidxarnold/glance/-/compare/v0.5.0...v0.5.1
[0.5.0]: https://gitlab.com/davidxarnold/glance/-/compare/v0.4.3...v0.5.0
[0.4.3]: https://gitlab.com/davidxarnold/glance/-/compare/v0.4.2...v0.4.3
[0.4.2]: https://gitlab.com/davidxarnold/glance/-/compare/v0.4.1...v0.4.2
[0.4.1]: https://gitlab.com/davidxarnold/glance/-/compare/v0.4.0...v0.4.1
[0.4.0]: https://gitlab.com/davidxarnold/glance/-/compare/v0.3.3...v0.4.0
[0.3.3]: https://gitlab.com/davidxarnold/glance/-/compare/v0.3.2...v0.3.3
[0.3.2]: https://gitlab.com/davidxarnold/glance/-/compare/v0.3.1...v0.3.2
[0.3.1]: https://gitlab.com/davidxarnold/glance/-/compare/v0.3.0...v0.3.1
[0.3.0]: https://gitlab.com/davidxarnold/glance/-/compare/v0.2.6...v0.3.0
[0.2.6]: https://gitlab.com/davidxarnold/glance/-/compare/v0.2.5...v0.2.6
[0.2.5]: https://gitlab.com/davidxarnold/glance/-/compare/v0.2.3...v0.2.5
[0.2.3]: https://gitlab.com/davidxarnold/glance/-/compare/v0.2.2...v0.2.3
[0.2.2]: https://gitlab.com/davidxarnold/glance/-/compare/v0.2.1...v0.2.2
[0.2.1]: https://gitlab.com/davidxarnold/glance/-/compare/v0.2.0...v0.2.1
[0.2.0]: https://gitlab.com/davidxarnold/glance/-/compare/v0.1.20...v0.2.0
[0.1.20]: https://gitlab.com/davidxarnold/glance/-/compare/v0.1.19...v0.1.20
[0.1.19]: https://gitlab.com/davidxarnold/glance/-/compare/v0.1.18...v0.1.19
[0.1.18]: https://gitlab.com/davidxarnold/glance/-/compare/v0.1.17...v0.1.18
[0.1.17]: https://gitlab.com/davidxarnold/glance/-/compare/v0.1.16...v0.1.17
[0.1.16]: https://gitlab.com/davidxarnold/glance/-/compare/v0.1.15...v0.1.16
[0.1.15]: https://gitlab.com/davidxarnold/glance/-/tags/v0.1.15
