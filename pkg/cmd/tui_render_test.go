package cmd

import (
	"context"
	"image"
	"strings"
	"testing"
	"time"

	ui "github.com/gizak/termui/v3"
	"github.com/gizak/termui/v3/widgets"
	"k8s.io/client-go/kubernetes/fake"
)

// frameFor fetches the current view and lays out its frame.
func frameFor(t *testing.T, state *TUIState) []ui.Drawable {
	t.Helper()
	header, data, metrics, err := fetchViewData(context.Background(), fake.NewClientset(), state)
	if err != nil {
		t.Fatal(err)
	}
	return buildFrame(state, header, data, metrics)
}

// drawnLines draws d and returns what it puts on each terminal line it
// covers, without trailing spaces.
func drawnLines(d ui.Drawable) []string {
	r := d.GetRect()
	buf := ui.NewBuffer(r)
	d.Draw(buf)
	var out []string
	for y := r.Min.Y; y < r.Max.Y; y++ {
		var line strings.Builder
		for x := r.Min.X; x < r.Max.X; x++ {
			line.WriteRune(buf.GetCell(image.Pt(x, y)).Rune)
		}
		out = append(out, strings.TrimRight(line.String(), " "))
	}
	return out
}

// frameTable returns the frame's table, which follows the summary bar unless
// the frame is compact.
func frameTable(t *testing.T, state *TUIState, frame []ui.Drawable) *widgets.Table {
	t.Helper()
	i := 1
	if state.compactMode {
		i = 0
	}
	table, ok := frame[i].(*widgets.Table)
	if !ok {
		t.Fatalf("frame[%d] is %T, want the table", i, frame[i])
	}
	return table
}

func TestBuildFrame(t *testing.T) {
	state := newTestTUIState(t)
	state.contextName = "test-context"
	frame := frameFor(t, state)

	// Summary, table, menu and status bar, top to bottom.
	if len(frame) != 4 {
		t.Fatalf("frame has %d widgets, want 4", len(frame))
	}
	summary := frame[0].(*widgets.Paragraph)
	for _, want := range []string{"[✓ 1](fg:green)", "[⊘ 1](fg:red)", "[Viewing Nodes:]", "[3/3]", "[test-context]"} {
		if !strings.Contains(summary.Text, want) {
			t.Errorf("summary lacks %q:\n%s", want, summary.Text)
		}
	}
	table := frameTable(t, state, frame)
	if got := table.GetRect(); got != image.Rect(0, 3, 160, 34) {
		t.Errorf("table at %v, want below the summary, leaving four lines for the bars", got)
	}
	// One row per node and a bar row under each: node-c, node-a, node-b.
	if len(table.Rows) != 7 || table.Rows[3][0] != "node-a" || !strings.Contains(table.Rows[4][2], "█") {
		t.Errorf("rows = %q", table.Rows)
	}
	// node-a uses 95% of its CPU, so it is red; others stay white.
	if table.RowStyles[3] != ui.NewStyle(ui.ColorRed) || table.RowStyles[5] != ui.NewStyle(ui.ColorWhite) {
		t.Errorf("row styles = %v", table.RowStyles)
	}
	menu, status := frame[2].(*widgets.Paragraph), frame[3].(*widgets.Paragraph)
	if menu.Text != menuText || menu.GetRect() != image.Rect(0, 34, 160, 36) {
		t.Errorf("menu at %v: %q", menu.GetRect(), menu.Text)
	}
	// Both lines of the menu are drawn, the second one included.
	if drawn := drawnLines(menu); len(drawn) != 2 ||
		!strings.HasPrefix(drawn[0], "  Views: [o]Nodes") || !strings.HasPrefix(drawn[1], "  Sort: [1]Status") ||
		!strings.HasSuffix(drawn[1], "[?]Settings [q]Quit") {
		t.Errorf("menu draws %q", drawn)
	}
	if !strings.HasPrefix(status.Text, " NODES | Updated: ") || !strings.Contains(status.Text, "Viewing Nodes: 3/3") ||
		status.GetRect() != image.Rect(0, 36, 160, 37) {
		t.Errorf("status bar at %v: %q", status.GetRect(), status.Text)
	}

	// Compact mode drops the summary and starts the table at the top.
	state.compactMode = true
	frame = frameFor(t, state)
	if len(frame) != 3 || frameTable(t, state, frame).GetRect() != image.Rect(0, 0, 160, 34) {
		t.Errorf("compact frame: %d widgets, table at %v", len(frame), frameTable(t, state, frame).GetRect())
	}

	// The settings panel, and the confirmation over it, are drawn last.
	state.showSettingsModal = true
	frame = frameFor(t, state)
	if panel, ok := frame[len(frame)-1].(*widgets.Table); !ok || !strings.Contains(panel.Title, "Settings") {
		t.Errorf("last widget is %T, want the settings panel", frame[len(frame)-1])
	}
	state.showConfirmDiscard = true
	frame = frameFor(t, state)
	if dialog, ok := frame[len(frame)-1].(*widgets.Paragraph); !ok || !strings.Contains(dialog.Title, "Confirm") {
		t.Errorf("last widget is %T, want the confirmation", frame[len(frame)-1])
	}
}

// TestBuildFrameRowStylesStartFresh checks that a row's color does not carry
// over to the row that takes its place, as when progress bars are toggled.
func TestBuildFrameRowStylesStartFresh(t *testing.T) {
	state := newTestTUIState(t)
	state.showBars = false
	if table := frameTable(t, state, frameFor(t, state)); table.RowStyles[2] != ui.NewStyle(ui.ColorRed) {
		t.Fatalf("without bars node-a is row 2 and red; styles %v", table.RowStyles)
	}
	state.showBars = true
	table := frameTable(t, state, frameFor(t, state))
	if style, ok := table.RowStyles[2]; ok {
		t.Errorf("row 2 is now node-c's bar row but kept node-a's style %v", style)
	}
}

func TestBuildFrameViews(t *testing.T) {
	state := newTestTUIState(t)

	// The selected namespace is highlighted, two rows per namespace with bars.
	state.mode, state.selectedNamespaceIndex = ViewNamespaces, 1
	table := frameTable(t, state, frameFor(t, state))
	if table.Rows[3][0] != "jobs" || table.RowStyles[3] != ui.NewStyle(ui.ColorBlack, ui.ColorCyan, ui.ModifierBold) {
		t.Errorf("selected row 3 = %q, style %v", table.Rows[3][0], table.RowStyles[3])
	}

	// Deployments and GPUs have no usage per row, so no row colors.
	for _, mode := range []ViewMode{ViewDeployments, ViewGPUs} {
		state.mode = mode
		table = frameTable(t, state, frameFor(t, state))
		if len(table.RowStyles) != 1 {
			t.Errorf("%s row styles = %v, want only the header", getModeString(mode), table.RowStyles)
		}
	}

	// Efficiency gets wider name and findings columns, and no colors.
	state.mode, state.showEfficiency = ViewPods, true
	table = frameTable(t, state, frameFor(t, state))
	if table.ColumnWidths == nil || len(table.RowStyles) != 1 {
		t.Errorf("efficiency widths %v, styles %v", table.ColumnWidths, table.RowStyles)
	}
}

func TestStatusLine(t *testing.T) {
	updated := time.Date(2026, 12, 28, 9, 5, 7, 0, time.UTC)
	state := &TUIState{
		mode: ViewPods, podLimit: 10, totalPods: 25, sortMode: SortByCPU, lastUpdate: updated,
		filterNodeGroup: "gpu", filterCapacityType: "spot", modalDirty: true,
	}
	want := " PODS | Updated: 09:05:07 | Viewing Pods: 10/25 | Filters: NodeGroup=gpu, Capacity=spot" +
		" | Sort: cpu ([1]status [2]name [3]cpu [4]memory) | [⚠ Unsaved Changes](fg:yellow) | [?]Settings [q]Quit"
	if got := statusLine(state); got != want {
		t.Errorf("status line\n got %q\nwant %q", got, want)
	}

	state = &TUIState{mode: ViewNamespaces, showEfficiency: true, filterCapacityType: "spot", lastUpdate: updated}
	want = " NAMESPACES (EFFICIENCY) | Updated: 09:05:07 | Filters: Capacity=spot" +
		" | Sort: name ([1]status [2]name [3]cpu [4]memory) | [?]Settings [q]Quit"
	if got := statusLine(state); got != want {
		t.Errorf("status line\n got %q\nwant %q", got, want)
	}
}

func TestSummaryBar(t *testing.T) {
	// Without usage there is nothing to summarize, only where we are.
	state := &TUIState{mode: ViewDeployments, contextName: "prod", cloudProvider: "AWS", cloudCluster: "eks-1"}
	summary := summaryBar(SummaryStats{}, 120, state)
	if strings.Contains(summary.Text, "Status:") || summary.GetRect() != image.Rect(0, 0, 120, 3) {
		t.Errorf("summary at %v: %q", summary.GetRect(), summary.Text)
	}
	for _, want := range []string{"[All Namespaces]", "[prod]", "[AWS]", "[eks-1]"} {
		if !strings.Contains(summary.Text, want) {
			t.Errorf("summary lacks %q: %q", want, summary.Text)
		}
	}
	state.selectedNamespace = "web"
	if summary = summaryBar(SummaryStats{}, 120, state); !strings.Contains(summary.Text, "[web]") {
		t.Errorf("summary lacks the namespace: %q", summary.Text)
	}

	// A large cluster says how many nodes are shown.
	state = &TUIState{mode: ViewNodes, nodeLimit: 20, totalNodes: 150}
	summary = summaryBar(SummaryStats{TotalItems: 1, HealthyCount: 1, AvgCPUUsage: 40}, 120, state)
	for _, want := range []string{"Status:", "40%", "Large cluster: showing 20 of 150 nodes"} {
		if !strings.Contains(summary.Text, want) {
			t.Errorf("summary lacks %q: %q", want, summary.Text)
		}
	}
	state = &TUIState{mode: ViewPods, podLimit: 100, totalPods: 7}
	if summary = summaryBar(SummaryStats{TotalItems: 1}, 120, state); !strings.Contains(summary.Text, "[7/7]") {
		t.Errorf("summary lacks the pod count: %q", summary.Text)
	}
}

// BenchmarkTUIFrame measures building and drawing one frame of each view on
// 1,000 nodes and 30,000 pods, from data fetched beforehand: what a refresh
// costs on top of BenchmarkTUIRefresh. It draws into buffers as ui.Render
// does, without writing to a terminal.
func BenchmarkTUIFrame(b *testing.B) {
	state := benchTUIState(b, 1000, 30)
	state.termWidth, state.termHeight = 160, 40
	ctx := context.Background()
	client := fake.NewClientset()
	for _, v := range []struct {
		name       string
		mode       ViewMode
		efficiency bool
		settings   bool
	}{
		{"nodes", ViewNodes, false, false},
		{"namespaces", ViewNamespaces, false, false},
		{"pods-all", ViewPods, false, false},
		{"gpus", ViewGPUs, false, false},
		{"pods-efficiency", ViewPods, true, false},
		{"settings-panel", ViewPods, false, true},
	} {
		state.mode, state.showEfficiency, state.showSettingsModal = v.mode, v.efficiency, v.settings
		if v.settings {
			initPendingState(state)
		}
		header, data, metrics, err := fetchViewData(ctx, client, state)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(v.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				for _, d := range buildFrame(state, header, data, metrics) {
					d.Draw(ui.NewBuffer(d.GetRect()))
				}
			}
		})
	}
}
