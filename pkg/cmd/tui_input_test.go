package cmd

import (
	"context"
	"path/filepath"
	"testing"

	ui "github.com/gizak/termui/v3"
	"github.com/spf13/viper"
)

// isolateConfig resets viper and sends config writes to a temporary file
// for the rest of the test, so that key presses never touch ~/.glance.
func isolateConfig(t *testing.T) string {
	t.Helper()
	resetViper(t)
	path := filepath.Join(t.TempDir(), "config")
	old := configPath
	configPath = path
	viper.SetConfigFile(path)
	t.Cleanup(func() { configPath = old })
	return path
}

// savedConfig reads the config file at path.
func savedConfig(t *testing.T, path string) *viper.Viper {
	t.Helper()
	v := viper.New()
	v.SetConfigFile(path)
	v.SetConfigType("yaml")
	if err := v.ReadInConfig(); err != nil {
		t.Fatalf("reading saved config: %v", err)
	}
	return v
}

// key returns a key press event.
func key(id string) ui.Event {
	return ui.Event{Type: ui.KeyboardEvent, ID: id}
}

// press sends keys to the TUI and returns the action for the last one.
func press(t *testing.T, state *TUIState, keys ...string) tuiAction {
	t.Helper()
	var action tuiAction
	for _, k := range keys {
		action = handleUIEvent(context.Background(), key(k), state)
	}
	return action
}

func TestHandleUIEventToggles(t *testing.T) {
	for _, tt := range []struct {
		key, config string
		field       func(*TUIState) *bool
	}{
		{"b", "show-bars", func(s *TUIState) *bool { return &s.showBars }},
		{"%", "show-percentages", func(s *TUIState) *bool { return &s.showPercentages }},
		{"c", "compact-mode", func(s *TUIState) *bool { return &s.compactMode }},
		{"r", "show-raw-resources", func(s *TUIState) *bool { return &s.showRawResources }},
		{"u", "show-gpu", func(s *TUIState) *bool { return &s.showGPU }},
		{"w", "show-cloud-provider", func(s *TUIState) *bool { return &s.showCloudInfo }},
		{"v", "show-node-version", func(s *TUIState) *bool { return &s.showNodeVersion }},
		{"a", "show-node-age", func(s *TUIState) *bool { return &s.showNodeAge }},
		{"g", "show-node-group", func(s *TUIState) *bool { return &s.showNodeGroup }},
	} {
		t.Run(tt.key, func(t *testing.T) {
			path := isolateConfig(t)
			state := &TUIState{}
			if got := press(t, state, tt.key); got != actionRefresh {
				t.Errorf("action = %v, want a refresh", got)
			}
			if !*tt.field(state) {
				t.Fatalf("%s did not turn the setting on", tt.key)
			}
			if !viper.GetBool(tt.config) || !savedConfig(t, path).GetBool(tt.config) {
				t.Errorf("%s = true was not saved to the config file", tt.config)
			}
			press(t, state, tt.key)
			if *tt.field(state) || savedConfig(t, path).GetBool(tt.config) {
				t.Errorf("pressing %s again did not turn %s off", tt.key, tt.config)
			}
		})
	}
}

func TestHandleUIEventViewsSortAndQuit(t *testing.T) {
	path := isolateConfig(t)
	state := &TUIState{mode: ViewPods, selectedNamespace: "web", selectedNamespaceIndex: 2}

	// n opens the Namespaces view from the top, for all namespaces.
	press(t, state, "n")
	if state.mode != ViewNamespaces || state.selectedNamespace != "" || state.selectedNamespaceIndex != 0 {
		t.Errorf("after n: mode %v, namespace %q, index %d", state.mode, state.selectedNamespace, state.selectedNamespaceIndex)
	}
	for k, mode := range map[string]ViewMode{"p": ViewPods, "o": ViewNodes, "d": ViewDeployments, "G": ViewGPUs} {
		press(t, state, k)
		if state.mode != mode {
			t.Errorf("%s: mode = %v, want %v", k, state.mode, mode)
		}
	}

	for _, tt := range []struct {
		key  string
		mode SortMode
	}{
		{"3", SortByCPU}, {"4", SortByMemory}, {"2", SortByName}, {"1", SortByStatus},
	} {
		press(t, state, tt.key)
		if state.sortMode != tt.mode || savedConfig(t, path).GetString("sort-by") != getSortModeString(tt.mode) {
			t.Errorf("%s: sort %v, saved %q", tt.key, state.sortMode, savedConfig(t, path).GetString("sort-by"))
		}
	}

	if got := press(t, state, "x"); got != actionRefresh {
		t.Errorf("an unbound key should just refresh, got %v", got)
	}
	for _, k := range []string{"q", "<C-c>"} {
		if got := press(t, state, k); got != actionQuit {
			t.Errorf("%s: action = %v, want quit", k, got)
		}
	}
}

func TestHandleUIEventEfficiency(t *testing.T) {
	state := &TUIState{mode: ViewNodes}
	press(t, state, "e")
	if state.showEfficiency {
		t.Error("the Nodes view has no efficiency table")
	}
	state.mode = ViewPods
	press(t, state, "e")
	if !state.efficiencyActive() {
		t.Error("e should show efficiency in the Pods view")
	}
	press(t, state, "e")
	if state.showEfficiency {
		t.Error("e again should hide it")
	}
}

func TestHandleUIEventNamespaceNavigation(t *testing.T) {
	state := newTestTUIState(t)
	state.mode = ViewNamespaces
	state.namespaceList = []string{"empty", "jobs", "web"}

	// ↑↓ move the selection within the list.
	press(t, state, "<Down>", "<Down>", "<Down>")
	if state.selectedNamespaceIndex != 2 {
		t.Errorf("index after three downs = %d, want 2", state.selectedNamespaceIndex)
	}
	press(t, state, "<Up>")
	press(t, state, "<Enter>")
	if state.mode != ViewPods || state.selectedNamespace != "jobs" {
		t.Fatalf("Enter on jobs: mode %v, namespace %q", state.mode, state.selectedNamespace)
	}

	// ←→ cycle through the cluster's namespaces, wrapping around.
	for _, tt := range []struct{ key, want string }{
		{"<Right>", "web"}, {"<Right>", "empty"}, {"<Left>", "web"},
	} {
		press(t, state, tt.key)
		if state.selectedNamespace != tt.want {
			t.Errorf("%s: namespace = %q, want %q", tt.key, state.selectedNamespace, tt.want)
		}
	}
	state.selectedNamespace = "" // all namespaces: → starts at the first
	press(t, state, "<Right>")
	if state.selectedNamespace != "empty" {
		t.Errorf("→ from all namespaces = %q, want empty", state.selectedNamespace)
	}

	// Arrows do nothing in the other views.
	state.mode, state.selectedNamespace = ViewNodes, "web"
	press(t, state, "<Right>", "<Down>", "<Enter>")
	if state.selectedNamespace != "web" || state.mode != ViewNodes {
		t.Errorf("arrows in the Nodes view changed the namespace to %q", state.selectedNamespace)
	}
}

// TestSettingsPanel walks through opening, changing, saving and discarding
// settings, and checks that closing the panel redraws the screen.
func TestSettingsPanel(t *testing.T) {
	path := isolateConfig(t)
	state := &TUIState{showBars: true, showPercentages: true, nodeLimit: 20, podLimit: 100, termWidth: 160, termHeight: 40}

	// ? opens the panel on its first setting and draws only the panel.
	if got := press(t, state, "?"); got != actionRedrawSettings || !state.showSettingsModal || state.modalSelectedRow != 3 {
		t.Fatalf("? = %v, open %v, row %d", got, state.showSettingsModal, state.modalSelectedRow)
	}
	// Space stages a change; nothing applies until it is saved.
	if got := press(t, state, "<Space>"); got != actionRedrawSettings || state.pendingShowBars || !state.showBars || !state.modalDirty {
		t.Fatalf("Space: action %v, pending bars %v, bars %v", got, state.pendingShowBars, state.showBars)
	}
	if overlay := settingsOverlay(state); len(overlay) != 1 {
		t.Errorf("the open panel draws %d widgets, want 1", len(overlay))
	}
	// s saves and closes, and the whole screen is redrawn at once.
	if got := press(t, state, "s"); got != actionRefresh || state.showSettingsModal || state.showBars {
		t.Fatalf("s: action %v, open %v, bars %v", got, state.showSettingsModal, state.showBars)
	}
	if savedConfig(t, path).GetBool("show-bars") {
		t.Error("show-bars = false was not saved")
	}

	// Esc with unsaved changes asks first: n returns to the panel, y discards.
	press(t, state, "?", "<Space>")
	if got := press(t, state, "<Escape>"); got != actionRedrawSettings || !state.showConfirmDiscard {
		t.Fatalf("Esc with changes: action %v, confirm %v", got, state.showConfirmDiscard)
	}
	if overlay := settingsOverlay(state); len(overlay) != 2 {
		t.Errorf("the confirmation draws %d widgets, want the panel and the dialog", len(overlay))
	}
	if got := press(t, state, "n"); got != actionRedrawSettings || state.showConfirmDiscard || !state.showSettingsModal {
		t.Fatalf("n: action %v, confirm %v, open %v", got, state.showConfirmDiscard, state.showSettingsModal)
	}
	if got := press(t, state, "<Escape>", "y"); got != actionRefresh || state.showSettingsModal || state.modalDirty {
		t.Fatalf("y: action %v, open %v, dirty %v", got, state.showSettingsModal, state.modalDirty)
	}
	if state.showBars {
		t.Error("discarded change was applied")
	}

	// Esc without changes just closes; a resize redraws everything.
	if got := press(t, state, "?", "<Resize>"); got != actionRefresh || !state.showSettingsModal {
		t.Errorf("resize with the panel open = %v", got)
	}
	if got := press(t, state, "<Escape>"); got != actionRefresh || state.showSettingsModal {
		t.Errorf("Esc without changes = %v, open %v", got, state.showSettingsModal)
	}
	if settingsOverlay(state) != nil {
		t.Error("a closed panel draws nothing")
	}
}

// TestSettingsPanelChangesEverySetting toggles every setting in the panel,
// adjusts both limits with ←→, and saves.
func TestSettingsPanelChangesEverySetting(t *testing.T) {
	path := isolateConfig(t)
	state := &TUIState{nodeLimit: 20, podLimit: 100, sortMode: SortByStatus, termWidth: 160, termHeight: 40}
	press(t, state, "?")

	rows := buildSettingsRows(state)
	selectRow := func(label string) {
		t.Helper()
		for i, row := range rows {
			if len(row) > 1 && row[1] == label {
				state.modalSelectedRow = i
				return
			}
		}
		t.Fatalf("no settings row %q", label)
	}
	for _, label := range []string{"Progress Bars", "Percentages", "Compact Mode", "Raw Resources",
		"Cloud Provider Info", "Node Version", "Node Age", "Node Group/Pool", "GPU Resources",
		"Sort by Name", "Sort by CPU", "Sort by Status", "Sort by Memory"} {
		selectRow(label)
		press(t, state, "<Enter>")
	}

	// ←→ change the limits by 10, within their bounds.
	selectRow(settingNodeLimit)
	press(t, state, "<Right>")
	if state.pendingNodeLimit != 30 {
		t.Errorf("node limit after → = %d, want 30", state.pendingNodeLimit)
	}
	for range 5 {
		press(t, state, "<Left>")
	}
	if state.pendingNodeLimit != 10 {
		t.Errorf("node limit after five ← = %d, want the minimum, 10", state.pendingNodeLimit)
	}
	for range 200 {
		press(t, state, "<Right>")
	}
	if state.pendingNodeLimit != 1000 {
		t.Errorf("node limit = %d, want the maximum, 1000", state.pendingNodeLimit)
	}
	selectRow(settingPodLimit)
	press(t, state, "<Right>")
	for range 1000 {
		press(t, state, "<Right>")
	}
	if state.pendingPodLimit != 10000 {
		t.Errorf("pod limit = %d, want the maximum, 10000", state.pendingPodLimit)
	}
	press(t, state, "<Left>")

	// Rows that are not settings do nothing.
	selectRow("Node Group Filter")
	press(t, state, "<Space>", "<Left>")

	if got := press(t, state, "s"); got != actionRefresh {
		t.Fatalf("s = %v", got)
	}
	if !state.showBars || !state.showPercentages || !state.compactMode || !state.showRawResources ||
		!state.showCloudInfo || !state.showNodeVersion || !state.showNodeAge || !state.showNodeGroup || !state.showGPU {
		t.Errorf("not every setting was turned on: %+v", state)
	}
	if state.sortMode != SortByMemory || state.nodeLimit != 1000 || state.podLimit != 9990 {
		t.Errorf("sort %v, limits %d/%d", state.sortMode, state.nodeLimit, state.podLimit)
	}
	saved := savedConfig(t, path)
	if saved.GetString("sort-by") != sortByMemory || saved.GetInt("node-limit") != 1000 || saved.GetInt("pod-limit") != 9990 {
		t.Errorf("saved sort %q, limits %d/%d", saved.GetString("sort-by"), saved.GetInt("node-limit"), saved.GetInt("pod-limit"))
	}
}

// TestSettingsPanelNavigation checks that ↑↓ and PageUp/PageDown only stop on
// settings, and that a short terminal scrolls the panel.
func TestSettingsPanelNavigation(t *testing.T) {
	state := &TUIState{termWidth: 100, termHeight: 12}
	press(t, state, "?")
	rows := buildSettingsRows(state)

	press(t, state, "<Down>", "<Down>", "<Down>", "<Down>")
	if got := rows[state.modalSelectedRow][1]; got != "Cloud Provider Info" {
		t.Errorf("fourth setting = %q, want Cloud Provider Info (titles and blank rows are skipped)", got)
	}
	if state.modalScrollOffset == 0 {
		t.Error("the panel should scroll in a 12-line terminal")
	}
	press(t, state, "<PageDown>", "<PageDown>", "<PageDown>")
	if row := state.modalSelectedRow; !isSelectableSettingsRow(rows[row]) || row < 20 {
		t.Errorf("PageDown stopped on row %d (%q)", row, rows[row])
	}
	press(t, state, "<PageUp>", "<PageUp>", "<PageUp>", "<PageUp>", "<Up>")
	if state.modalSelectedRow != 3 || state.modalScrollOffset != 0 {
		t.Errorf("back at the top: row %d, offset %d, want 3 and 0", state.modalSelectedRow, state.modalScrollOffset)
	}
}

// TestSettingsPanelPaging checks that PageUp and PageDown move a whole page
// when that row is a setting, else to the nearest setting back towards where
// they started, and that PageDown reaches the last setting. They used to stop
// one setting short.
func TestSettingsPanelPaging(t *testing.T) {
	state := &TUIState{termWidth: 100, termHeight: 15} // ten rows of settings on screen
	press(t, state, "?")
	rows := buildSettingsRows(state)
	for i, step := range []struct{ key, want string }{
		{"<PageDown>", "GPU Resources"},        // ten rows down
		{"<PageDown>", settingPodLimit},        // ten rows down
		{"<PageDown>", "Capacity Type Filter"}, // the last setting
		{"<PageDown>", "Capacity Type Filter"}, // stays there
		{"<PageUp>", "Sort by Name"},           // ten rows up
		{"<PageUp>", "Cloud Provider Info"},    // ten rows up is a blank row
		{"<PageUp>", "Progress Bars"},          // the first setting
	} {
		press(t, state, step.key)
		if got := rows[state.modalSelectedRow][1]; got != step.want {
			t.Errorf("step %d, %s: selected %q, want %q", i+1, step.key, got, step.want)
		}
	}
}
