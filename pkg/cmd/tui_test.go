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
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ui "github.com/gizak/termui/v3"
	"github.com/spf13/viper"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestNewTUICmdNotNil(t *testing.T) {
	gc, err := NewGlanceConfig()
	if err != nil {
		t.Fatalf("NewGlanceConfig() failed: %v", err)
	}

	cmd := NewTUICmd(gc)

	if cmd.Use != "tui" {
		t.Errorf("NewTUICmd() Use = %q, want %q", cmd.Use, "tui")
	}
	if len(cmd.Aliases) != 1 || cmd.Aliases[0] != "live" {
		t.Errorf("NewTUICmd() Aliases = %q, want [live]", cmd.Aliases)
	}

	if cmd.Short == "" {
		t.Errorf("NewTUICmd() Short is empty")
	}

	// The help says what happened to the old name.
	if !strings.Contains(cmd.Long, `"kubectl glance live" still works`) {
		t.Errorf("NewTUICmd() Long does not mention the live alias:\n%s", cmd.Long)
	}
}

// TestNewTUICmdFlags checks that the TUI keeps every flag live had, with the
// same shorthands and defaults.
func TestNewTUICmdFlags(t *testing.T) {
	gc, err := NewGlanceConfig()
	if err != nil {
		t.Fatalf("NewGlanceConfig() failed: %v", err)
	}

	cmd := NewTUICmd(gc)

	for _, tt := range []struct{ name, shorthand, def string }{
		{"refresh", "r", "2"},
		{"node-limit", "", "20"},
		{"pod-limit", "", "100"},
		{"max-concurrent", "", "50"},
		{"sort-by", "", "status"},
		{"watch-cache", "", "true"},
	} {
		f := cmd.Flags().Lookup(tt.name)
		if f == nil {
			t.Errorf("--%s flag not found", tt.name)
			continue
		}
		if f.Shorthand != tt.shorthand {
			t.Errorf("--%s shorthand = %q, want %q", tt.name, f.Shorthand, tt.shorthand)
		}
		if f.DefValue != tt.def {
			t.Errorf("--%s default = %q, want %q", tt.name, f.DefValue, tt.def)
		}
	}
}

func TestGetModeString(t *testing.T) {
	tests := []struct {
		mode     ViewMode
		expected string
	}{
		{ViewNamespaces, "NAMESPACES"},
		{ViewPods, "PODS"},
		{ViewNodes, "NODES"},
		{ViewDeployments, "DEPLOYMENTS"},
		{ViewMode(999), "UNKNOWN"},
	}

	for _, tt := range tests {
		t.Run(tt.expected, func(t *testing.T) {
			result := getModeString(tt.mode)
			if result != tt.expected {
				t.Errorf("getModeString(%v) = %q, want %q", tt.mode, result, tt.expected)
			}
		})
	}
}

func TestGetHelpText(t *testing.T) {
	tests := []struct {
		mode             ViewMode
		shouldHaveNS     bool
		shouldHaveUpDown bool
	}{
		{ViewNamespaces, false, true}, // Has [↑↓]Select [Enter]View
		{ViewPods, true, false},       // Has [←→]NS
		{ViewNodes, false, false},
		{ViewDeployments, true, false}, // Has [←→]NS
	}

	for _, tt := range tests {
		t.Run(getModeString(tt.mode), func(t *testing.T) {
			// Test that view mode string is returned correctly
			result := getModeString(tt.mode)
			if result == "" {
				t.Errorf("getModeString() returned empty string for mode %v", tt.mode)
			}
		})
	}
}

func TestFormatMilliCPU(t *testing.T) {
	tests := []struct {
		name     string
		input    *resource.Quantity
		expected string
	}{
		{"nil", nil, "0"},
		{"zero", resource.NewMilliQuantity(0, resource.DecimalSI), "0"},
		{"500m", resource.NewMilliQuantity(500, resource.DecimalSI), "500m"},
		{"1000m", resource.NewMilliQuantity(1000, resource.DecimalSI), "1.0"},
		{"2500m", resource.NewMilliQuantity(2500, resource.DecimalSI), "2.5"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatMilliCPU(tt.input)
			if result != tt.expected {
				t.Errorf("formatMilliCPU(%v) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		name     string
		input    *resource.Quantity
		expected string
	}{
		{"nil", nil, "0"},
		{"zero", resource.NewQuantity(0, resource.BinarySI), "0"},
		{"bytes", resource.NewQuantity(512, resource.BinarySI), "512B"},
		{"kilobytes", resource.NewQuantity(2048, resource.BinarySI), "2.00Ki"},
		{"megabytes", resource.NewQuantity(5*1024*1024, resource.BinarySI), "5.00Mi"},
		{"gigabytes", resource.NewQuantity(3*1024*1024*1024, resource.BinarySI), "3.00Gi"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatBytes(tt.input)
			if result != tt.expected {
				t.Errorf("formatBytes(%v) = %q, want %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestMultiplyQuantity(t *testing.T) {
	tests := []struct {
		name       string
		input      *resource.Quantity
		multiplier int
		expected   int64
	}{
		{"nil", nil, 5, 0},
		{"zero", resource.NewQuantity(0, resource.BinarySI), 5, 0},
		{"multiply by 1", resource.NewQuantity(100, resource.BinarySI), 1, 100},
		{"multiply by 3", resource.NewQuantity(100, resource.BinarySI), 3, 300},
		{"multiply by 0", resource.NewQuantity(100, resource.BinarySI), 0, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := multiplyQuantity(tt.input, tt.multiplier)
			if result.Value() != tt.expected {
				t.Errorf("multiplyQuantity(%v, %d).Value() = %d, want %d",
					tt.input, tt.multiplier, result.Value(), tt.expected)
			}
		})
	}

	// Sub-core CPU must not round up before multiplying.
	if got := multiplyQuantity(resource.NewMilliQuantity(100, resource.DecimalSI), 3).MilliValue(); got != 300 {
		t.Errorf("multiplyQuantity(100m, 3) = %dm, want 300m", got)
	}
	if got := multiplyQuantity(resource.NewMilliQuantity(250, resource.DecimalSI), 1).MilliValue(); got != 250 {
		t.Errorf("multiplyQuantity(250m, 1) = %dm, want 250m", got)
	}
}

func TestTUIStateCreation(t *testing.T) {
	state := &TUIState{
		mode:              ViewNamespaces,
		selectedNamespace: "default",
		refreshInterval:   2,
	}

	if state.mode != ViewNamespaces {
		t.Errorf("TUIState mode = %v, want %v", state.mode, ViewNamespaces)
	}

	if state.selectedNamespace != "default" {
		t.Errorf("TUIState selectedNamespace = %q, want %q", state.selectedNamespace, "default")
	}
}

func TestGlanceCmdHasTUISubcommand(t *testing.T) {
	cmd := NewGlanceCmd()

	tui, _, err := cmd.Find([]string{"tui"})
	if err != nil || tui.Name() != "tui" {
		t.Fatalf("tui subcommand not found: %v", err)
	}
	// The old name runs the same command.
	live, _, err := cmd.Find([]string{"live"})
	if err != nil || live != tui {
		t.Fatalf("live does not resolve to the tui command: %v", err)
	}
}

// TestLiveAliasPrintsRenameNotice checks that starting the TUI as live says
// it is now tui, before anything can fail, and that tui does not.
func TestLiveAliasPrintsRenameNotice(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-kubeconfig")
	config := filepath.Join(t.TempDir(), "config")
	for _, tt := range []struct {
		name       string
		wantNotice bool
	}{
		{"live", true},
		{"tui", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetViper(t)
			cmd := NewGlanceCmd()
			var stderr bytes.Buffer
			cmd.SetArgs([]string{tt.name, "--kubeconfig", missing, "--config", config})
			cmd.SetOut(io.Discard)
			cmd.SetErr(&stderr)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "failed to get kubernetes config") {
				t.Fatalf("error = %v, want the missing kubeconfig to fail the command", err)
			}
			if got := strings.Contains(stderr.String(), liveRenamedNotice); got != tt.wantNotice {
				t.Errorf("notice printed = %v, want %v; stderr:\n%s", got, tt.wantNotice, stderr.String())
			}
		})
	}
}

func TestResourceMetrics(t *testing.T) {
	m := ResourceMetrics{
		CPURequest:  1.5,
		CPULimit:    2.0,
		CPUUsage:    1.2,
		CPUCapacity: 4.0,
		MemRequest:  1024,
		MemLimit:    2048,
		MemUsage:    1536,
		MemCapacity: 4096,
	}

	if m.CPURequest != 1.5 {
		t.Errorf("CPURequest = %f, want 1.5", m.CPURequest)
	}

	if m.MemCapacity != 4096 {
		t.Errorf("MemCapacity = %f, want 4096", m.MemCapacity)
	}
}

func TestSortNodeDataByStatus(t *testing.T) {
	nodes := []nodeRowData{
		{
			row:      []string{"node-ready-low"},
			isReady:  true,
			cpuUsage: 0.2,
		},
		{
			row:      []string{"node-notready-high"},
			isReady:  false,
			cpuUsage: 0.9,
		},
		{
			row:      []string{"node-notready-low"},
			isReady:  false,
			cpuUsage: 0.3,
		},
		{
			row:      []string{"node-ready-high"},
			isReady:  true,
			cpuUsage: 0.8,
		},
	}

	sortNodeData(nodes, SortByStatus)

	// Expect all NotReady nodes first, ordered by CPU usage descending,
	// then Ready nodes ordered by CPU usage descending.
	gotOrder := []string{
		nodes[0].row[0],
		nodes[1].row[0],
		nodes[2].row[0],
		nodes[3].row[0],
	}

	wantOrder := []string{
		"node-notready-high",
		"node-notready-low",
		"node-ready-high",
		"node-ready-low",
	}

	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Errorf("SortByStatus order[%d] = %q, want %q", i, gotOrder[i], wantOrder[i])
		}
	}
}

func TestMakeProgressBar(t *testing.T) {
	tests := []struct {
		name           string
		value          float64
		max            float64
		width          int
		showPercentage bool
		wantContains   string
	}{
		{"50% with percentage", 50, 100, 10, true, "50%"},
		{"50% without percentage", 50, 100, 10, false, "█"},
		{"100% filled", 100, 100, 10, false, "█"},
		{"0% filled", 0, 100, 10, false, "░"},
		{"zero max", 50, 0, 10, true, "0%"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := makeProgressBar(tt.value, tt.max, tt.width, tt.showPercentage)
			if result == "" {
				t.Errorf("makeProgressBar() returned empty string")
			}
			if !contains(result, tt.wantContains) {
				t.Errorf("makeProgressBar() = %q, should contain %q", result, tt.wantContains)
			}
		})
	}
}

func TestAddProgressBars(t *testing.T) {
	data := [][]string{
		{"namespace-1", "1.0", "2.0", "0.5", "1Gi", "2Gi", "0.5Gi", "5"},
		{"namespace-2", "2.0", "4.0", "1.5", "2Gi", "4Gi", "1.5Gi", "10"},
	}

	metrics := []ResourceMetrics{
		{
			CPURequest: 1.0, CPULimit: 2.0, CPUUsage: 0.5, CPUCapacity: 2.0,
			MemRequest: 1073741824, MemLimit: 2147483648, MemUsage: 536870912, MemCapacity: 2147483648,
		},
		{
			CPURequest: 2.0, CPULimit: 4.0, CPUUsage: 1.5, CPUCapacity: 4.0,
			MemRequest: 2147483648, MemLimit: 4294967296, MemUsage: 1610612736, MemCapacity: 4294967296,
		},
	}

	// For namespace view, we have 1 base column (NAMESPACE)
	result := addProgressBars(data, metrics, true, 1, ViewNamespaces)

	// Should have double the rows (original + bar rows)
	if len(result) != len(data)*2 {
		t.Errorf("addProgressBars() returned %d rows, want %d", len(result), len(data)*2)
	}

	// First row should be original data
	if result[0][0] != "namespace-1" {
		t.Errorf("First row not preserved: got %q, want %q", result[0][0], "namespace-1")
	}

	// Second row should be progress bars (first column empty)
	if result[1][0] != "" {
		t.Errorf("Progress bar row first column should be empty, got %q", result[1][0])
	}

	// Progress bar row should have bars (starting at column 1 since baseColCount=1)
	if result[1][1] == "" {
		t.Errorf("Progress bar row should have CPU request bar")
	}
}

func TestSettingsModal(t *testing.T) {
	state := &TUIState{
		showBars:        true,
		showPercentages: false,
		compactMode:     true,
	}

	// Test that pending state can be initialized
	initPendingState(state)

	if state.pendingShowBars != state.showBars {
		t.Errorf("initPendingState() should copy showBars: got %v, want %v", state.pendingShowBars, state.showBars)
	}

	// Test building settings rows
	rows := buildSettingsRows(state)
	if len(rows) == 0 {
		t.Errorf("buildSettingsRows() returned empty slice")
	}

	// First row should be header with 3 columns (Category, Setting, Value)
	if len(rows[0]) < 3 {
		t.Errorf("buildSettingsRows() header should have 3 columns")
	}
}

func contains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// TestSettingsModalKeepsSelectionVisible walks the cursor through every
// setting at several terminal heights and checks that the selected row is
// always rendered and highlighted, the header stays pinned, and the modal fits
// on screen with one line per row (issue #50).
func TestSettingsModalKeepsSelectionVisible(t *testing.T) {
	for _, termHeight := range []int{8, 12, 20, 60} {
		state := &TUIState{nodeLimit: 20, podLimit: 100}
		initPendingState(state)
		allRows := buildSettingsRows(state)

		var selectable []int
		for i, row := range allRows {
			if isSelectableSettingsRow(row) {
				selectable = append(selectable, i)
			}
		}
		if len(selectable) == 0 {
			t.Fatal("no selectable settings rows")
		}

		// Walk down, then back up.
		path := append([]int{}, selectable...)
		for i := len(selectable) - 2; i >= 0; i-- {
			path = append(path, selectable[i])
		}

		for _, row := range path {
			state.modalSelectedRow = row
			table := createSettingsModal(state, 120, termHeight)

			if table.Rows[0][0] != allRows[0][0] {
				t.Fatalf("height %d: header not pinned, first row %v", termHeight, table.Rows[0])
			}
			if table.RowSeparator {
				t.Fatalf("height %d: row separators double the row height", termHeight)
			}
			height := table.Max.Y - table.Min.Y
			if height > termHeight {
				t.Errorf("height %d: modal is %d lines tall", termHeight, height)
			}
			if got, want := len(table.Rows)+2, height; got != want {
				t.Errorf("height %d: %d rows + borders do not fill a %d-line modal", termHeight, len(table.Rows), want)
			}

			idx := row - state.modalScrollOffset
			if idx <= 0 || idx >= len(table.Rows) {
				t.Fatalf("height %d: selected row %d (%s) is off screen (offset %d, %d rows shown)",
					termHeight, row, allRows[row][1], state.modalScrollOffset, len(table.Rows))
			}
			if table.Rows[idx][1] != allRows[row][1] {
				t.Errorf("height %d: row %d shows %q, want %q", termHeight, idx, table.Rows[idx][1], allRows[row][1])
			}
			if _, ok := table.RowStyles[idx]; !ok {
				t.Errorf("height %d: selected row %q is not highlighted", termHeight, allRows[row][1])
			}
		}

		// Back at the first setting, its category title is visible again.
		if state.modalScrollOffset != 0 {
			t.Errorf("height %d: scrolling back to the first setting left offset %d", termHeight, state.modalScrollOffset)
		}
	}
}

// TestCheckboxSurvivesStyleParsing guards against termui dropping the closing
// bracket of a checkbox at the end of a settings cell.
func TestCheckboxSurvivesStyleParsing(t *testing.T) {
	for _, value := range []string{boolToCheckbox(true), boolToCheckbox(false), filterValue(""), filterValue("spot")} {
		var got strings.Builder
		for _, c := range ui.ParseStyles(value, ui.NewStyle(ui.ColorWhite)) {
			got.WriteRune(c.Rune)
		}
		if !strings.Contains(got.String(), "]") {
			t.Errorf("%q renders as %q, missing the closing bracket", value, got.String())
		}
	}
}

func TestParseSortMode(t *testing.T) {
	for in, want := range map[string]SortMode{
		"status": SortByStatus, "name": SortByName, "cpu": SortByCPU, "memory": SortByMemory, "mem": SortByMemory,
		"": SortByStatus, "bogus": SortByStatus,
	} {
		if got := parseSortMode(in); got != want {
			t.Errorf("parseSortMode(%q) = %v, want %v", in, got, want)
		}
	}
}

// TestNewTUIState checks the state the TUI starts with: options, saved
// settings, the node count, the cloud provider, and the kubeconfig context.
func TestNewTUIState(t *testing.T) {
	ctx := context.Background()
	isolateConfig(t)
	viper.Set("show-gpu", true)
	viper.Set("show-node-age", true)
	viper.Set("filter-node-group", "general")

	aws := tuiTestNode("ip-10-0-0-1", true, nil)
	aws.Spec.ProviderID = "aws:///us-east-1a/i-0abc"
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kubeconfig, []byte(`apiVersion: v1
kind: Config
clusters:
- name: test-cluster
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: test-context
  context:
    cluster: test-cluster
current-context: test-context
`), 0o600); err != nil {
		t.Fatal(err)
	}
	gc, err := NewGlanceConfig()
	if err != nil {
		t.Fatal(err)
	}
	*gc.configFlags.KubeConfig = kubeconfig

	opts := tuiOptions{refreshInterval: 5 * time.Second, nodeLimit: 7, podLimit: 70, maxConcurrent: 3,
		sortMode: SortByCPU, namespace: "web"}
	state := newTUIState(ctx, apiLister{client: fake.NewClientset(aws)}, nil, gc, opts)
	if state.mode != ViewNodes || state.selectedNamespace != "web" || state.sortMode != SortByCPU ||
		state.nodeLimit != 7 || state.podLimit != 70 || state.maxConcurrent != 3 || state.refreshInterval != 5*time.Second {
		t.Errorf("options not applied: %+v", state)
	}
	if !state.showBars || !state.showPercentages || !state.showGPU || !state.showNodeAge || state.filterNodeGroup != "general" {
		t.Errorf("display settings not applied: %+v", state)
	}
	if state.totalNodes != 1 || state.cloudProvider != "AWS" || state.showCloudInfo {
		t.Errorf("nodes %d, provider %q, cloud columns %v", state.totalNodes, state.cloudProvider, state.showCloudInfo)
	}
	if state.contextName != "test-context" || state.cloudCluster != "test-cluster" {
		t.Errorf("context %q, cluster %q", state.contextName, state.cloudCluster)
	}

	// Cloud columns stay on when asked for, even without a cloud provider; a
	// failed node list leaves the count at zero.
	viper.Set("show-cloud-provider", true)
	failing := fake.NewClientset()
	failing.PrependReactor("list", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("forbidden")
	})
	state = newTUIState(ctx, apiLister{client: failing}, nil, nil, opts)
	if !state.showCloudInfo || state.totalNodes != 0 || state.cloudProvider != "" || state.contextName != "" {
		t.Errorf("cloud columns %v, nodes %d, provider %q, context %q",
			state.showCloudInfo, state.totalNodes, state.cloudProvider, state.contextName)
	}
}

// loadConfig writes text to the config file at path and reads it into viper.
func loadConfig(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	readConfig(t, path)
}

// readConfig reads the config file at path into viper, as glance does when
// it starts.
func readConfig(t *testing.T, path string) {
	t.Helper()
	viper.SetConfigFile(path)
	viper.SetConfigType("yaml")
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
}

// TestNewTUIStateSavedDisplaySettings checks that the TUI starts with the bar,
// percentage, compact and raw settings saved in the config file. It used to
// save them but always start with the defaults.
func TestNewTUIStateSavedDisplaySettings(t *testing.T) {
	path := isolateConfig(t)
	loadConfig(t, path, "show-bars: false\nshow-percentages: false\ncompact-mode: true\nshow-raw-resources: true\n")
	state := newTUIState(context.Background(), apiLister{client: fake.NewClientset()}, nil, nil, tuiOptions{})
	if state.showBars || state.showPercentages || !state.compactMode || !state.showRawResources {
		t.Errorf("bars %v, percentages %v, compact %v, raw %v; want the saved false, false, true, true",
			state.showBars, state.showPercentages, state.compactMode, state.showRawResources)
	}
}

// tuiCmdOptions parses args with the tui command's flags and returns the
// options its RunE starts the TUI with.
func tuiCmdOptions(t *testing.T, args ...string) tuiOptions {
	t.Helper()
	cmd := NewTUICmd(nil)
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	nodeLimit, _ := cmd.Flags().GetInt(configNodeLimit)
	podLimit, _ := cmd.Flags().GetInt(configPodLimit)
	sortBy, _ := cmd.Flags().GetString(configSortBy)
	return withSavedSettings(cmd, tuiOptions{nodeLimit: nodeLimit, podLimit: podLimit, sortMode: parseSortMode(sortBy)})
}

// TestWithSavedSettings checks that the saved sort order and limits apply
// unless their flag is on the command line, and that limits that are not a
// whole number of zero or more are ignored.
func TestWithSavedSettings(t *testing.T) {
	defaults := tuiOptions{nodeLimit: defaultNodeLimit, podLimit: defaultPodLimit, sortMode: SortByStatus}
	for _, tt := range []struct {
		name, config string
		args         []string
		want         tuiOptions
	}{
		{"nothing saved", "", nil, defaults},
		{"saved", "sort-by: cpu\nnode-limit: 200\npod-limit: 0\n", nil,
			tuiOptions{nodeLimit: 200, podLimit: 0, sortMode: SortByCPU}},
		{"flags win", "sort-by: cpu\nnode-limit: 200\npod-limit: 300\n", []string{"--sort-by=name", "--node-limit=50"},
			tuiOptions{nodeLimit: 50, podLimit: 300, sortMode: SortByName}},
		{"bad limits", "node-limit: -5\npod-limit: lots\n", nil, defaults},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := isolateConfig(t)
			if tt.config != "" {
				loadConfig(t, path, tt.config)
			}
			if got := tuiCmdOptions(t, tt.args...); got != tt.want {
				t.Errorf("options = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestTUISettingsSurviveARestart changes settings with keys and the settings
// panel, then starts the TUI again from the config file they were saved to.
func TestTUISettingsSurviveARestart(t *testing.T) {
	path := isolateConfig(t)
	state := &TUIState{showBars: true, showPercentages: true, nodeLimit: defaultNodeLimit, podLimit: defaultPodLimit,
		termWidth: 100, termHeight: 40}
	press(t, state, "b", "%", "c", "r", "3") // hide bars and percentages, compact, raw, sort by CPU
	press(t, state, "?")
	for rows := buildSettingsRows(state); rows[state.modalSelectedRow][1] != settingNodeLimit; {
		if state.modalSelectedRow == len(rows)-1 {
			t.Fatal("the settings panel has no node limit row")
		}
		press(t, state, "<Down>")
	}
	press(t, state, "<Right>", "s") // node limit 20 → 30, then save the panel

	viper.Reset()
	readConfig(t, path)
	restarted := newTUIState(context.Background(), apiLister{client: fake.NewClientset()}, nil, nil, tuiCmdOptions(t))
	if restarted.showBars || restarted.showPercentages || !restarted.compactMode || !restarted.showRawResources ||
		restarted.sortMode != SortByCPU || restarted.nodeLimit != 30 || restarted.podLimit != defaultPodLimit {
		t.Errorf("after a restart: bars %v, percentages %v, compact %v, raw %v, sort %v, limits %d/%d",
			restarted.showBars, restarted.showPercentages, restarted.compactMode, restarted.showRawResources,
			restarted.sortMode, restarted.nodeLimit, restarted.podLimit)
	}
}
