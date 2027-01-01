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
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/viper"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestNewGlanceConfig(t *testing.T) {
	// Skip this test in CI environments where kubeconfig is not available
	if os.Getenv("CI") != "" || os.Getenv("GITLAB_CI") != "" {
		t.Skip("Skipping test in CI environment - no kubeconfig available")
	}

	gc, err := NewGlanceConfig()

	if err != nil {
		t.Errorf("NewGlanceConfig() returned error: %v", err)
		return
	}

	if gc.configFlags == nil {
		t.Errorf("NewGlanceConfig() configFlags is nil")
	}

	// restConfig is now populated lazily in RunE, so it should be nil initially
	if gc.restConfig != nil {
		t.Errorf("NewGlanceConfig() restConfig should be nil (lazy loaded)")
	}
}
func TestNewGlanceCmdNotNil(t *testing.T) {
	cmd := NewGlanceCmd()

	if cmd.Use != "glance" {
		t.Errorf("NewGlanceCmd() Use = %q, want %q", cmd.Use, "glance")
	}

	if cmd.Short == "" {
		t.Errorf("NewGlanceCmd() Short is empty")
	}

	if cmd.Long == "" {
		t.Errorf("NewGlanceCmd() Long is empty")
	}
}
func TestGetSelectors(t *testing.T) {
	tests := []struct {
		name      string
		label     string
		field     string
		wantLabel string
		wantField string
		wantErr   bool
	}{
		{name: "none"},
		{name: "label only", label: "app=web", wantLabel: "app=web"},
		{name: "field only", field: "status.phase=Running", wantField: "status.phase=Running"},
		{
			name: "label and field", label: "app=web", field: "status.phase=Running",
			wantLabel: "app=web", wantField: "status.phase=Running",
		},
		{name: "invalid label", label: "app=web status.phase=Running", wantErr: true},
		{name: "invalid field", field: "status.phase", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Set("selector", tt.label)
			viper.Set("field-selector", tt.field)
			t.Cleanup(func() {
				viper.Set("selector", "")
				viper.Set("field-selector", "")
			})

			labelSelector, fieldSelector, err := getSelectors()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got label=%q field=%q", labelSelector, fieldSelector)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := labelSelector.String(); got != tt.wantLabel {
				t.Errorf("label selector = %q, want %q", got, tt.wantLabel)
			}
			if got := fieldSelector.String(); got != tt.wantField {
				t.Errorf("field selector = %q, want %q", got, tt.wantField)
			}
		})
	}
}

// TestGlanceCmdPrintsErrorOnce verifies that RunE returns errors without
// printing them, leaving the single user-facing print to the entrypoint.
func TestGlanceCmdPrintsErrorOnce(t *testing.T) {
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	// Point at a closed local port so the first API call fails fast.
	const kubeconfigYAML = `apiVersion: v1
kind: Config
clusters:
- name: unreachable
  cluster:
    server: https://127.0.0.1:1
contexts:
- name: unreachable
  context:
    cluster: unreachable
    user: nobody
current-context: unreachable
users:
- name: nobody
  user:
    token: test
`
	if err := os.WriteFile(kubeconfig, []byte(kubeconfigYAML), 0o600); err != nil {
		t.Fatalf("failed to write kubeconfig: %v", err)
	}

	oldCfgFile := cfgFile
	cfgFile = filepath.Join(dir, "config")
	t.Cleanup(func() { cfgFile = oldCfgFile })

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	oldStderr := os.Stderr
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = oldStderr })

	cmd := NewGlanceCmd()
	cmd.SetArgs([]string{"--kubeconfig", kubeconfig, "--request-timeout", "5s"})
	execErr := cmd.Execute()

	_ = w.Close()
	os.Stderr = oldStderr
	captured, _ := io.ReadAll(r)

	if execErr == nil {
		t.Fatal("expected an error from an unreachable cluster")
	}
	if strings.Contains(string(captured), execErr.Error()) {
		t.Errorf("RunE printed the error to stderr; the entrypoint prints it too:\n%s", captured)
	}
}

func TestNewGlanceCmdFlags(t *testing.T) {
	cmd := NewGlanceCmd()

	if cmd.PersistentFlags() == nil {
		t.Errorf("Glance command persistent flags is nil")
	}

	// Check that important flags were added
	if cmd.PersistentFlags().Lookup("selector") == nil {
		t.Errorf("selector flag not found")
	}

	if cmd.PersistentFlags().Lookup("output") == nil {
		t.Errorf("output flag not found")
	}

	if cmd.PersistentFlags().Lookup("show-cloud-provider") == nil {
		t.Errorf("show-cloud-provider flag not found")
	}

	// -l matches kubectl's shorthand for --selector, and is used throughout
	// the README.
	if f := cmd.PersistentFlags().ShorthandLookup("l"); f == nil || f.Name != "selector" {
		t.Errorf("-l should be the shorthand for --selector, got %v", f)
	}
	if cmd.PersistentFlags().Lookup("config") == nil {
		t.Errorf("config flag not found")
	}
	// Subcommands inherit both.
	for _, sub := range []string{"pods", "deployments", "gpus", "tui", "live"} {
		c, _, err := cmd.Find([]string{sub})
		if err != nil {
			t.Fatalf("subcommand %s not found: %v", sub, err)
		}
		if c.InheritedFlags().ShorthandLookup("l") == nil || c.InheritedFlags().Lookup("config") == nil {
			t.Errorf("%s does not inherit -l/--config", sub)
		}
	}
}

func TestIsMetricsServerNotAvailable(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected bool
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			name:     "NotFound error from API",
			err:      k8serrors.NewNotFound(schema.GroupResource{Group: "metrics.k8s.io", Resource: "nodes"}, "foo"),
			expected: true,
		},
		{
			name:     "generic metrics.k8s.io missing message",
			err:      errors.New("the server could not find the requested resource (get pods.metrics.k8s.io)"),
			expected: true,
		},
		{
			name:     "unrelated error",
			err:      errors.New("some other failure"),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isMetricsServerNotAvailable(tt.err)
			if result != tt.expected {
				t.Errorf("isMetricsServerNotAvailable(%v) = %v, want %v", tt.err, result, tt.expected)
			}
		})
	}
}

// TestAllNamespacesFlag checks that pods and deployments accept -A and that it
// selects all namespaces (issue #35).
func TestAllNamespacesFlag(t *testing.T) {
	cmd := NewGlanceCmd()
	for _, sub := range []string{"pods", "deployments"} {
		c, _, err := cmd.Find([]string{sub})
		if err != nil {
			t.Fatalf("subcommand %s not found: %v", sub, err)
		}
		if f := c.Flags().ShorthandLookup("A"); f == nil || f.Name != "all-namespaces" {
			t.Errorf("%s: -A should be the shorthand for --all-namespaces, got %v", sub, f)
		}
	}

	gc, err := NewGlanceConfig()
	if err != nil {
		t.Fatalf("NewGlanceConfig: %v", err)
	}
	if got := resolveNamespace(gc, true); got != "" {
		t.Errorf("resolveNamespace(all) = %q, want all namespaces", got)
	}
	ns := "team-a"
	gc.configFlags.Namespace = &ns
	if got := resolveNamespace(gc, false); got != ns {
		t.Errorf("resolveNamespace(-n %s) = %q", ns, got)
	}
	if got := resolveNamespace(gc, true); got != "" {
		t.Errorf("-A should override -n, got %q", got)
	}
}

// TestTUISavesOnlyItsOwnSettings checks that TUI keys save their setting and
// keep the rest of the config file, but not the command-line flags of the
// run. Writing viper's whole state used to save them all, so that
// "tui -l app=web" followed by any toggle filtered every later run.
func TestTUISavesOnlyItsOwnSettings(t *testing.T) {
	path := isolateConfig(t)
	if err := os.WriteFile(path, []byte("log-level: debug\nselector: team=web\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.SetConfigType("yaml")
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	// Flags for this run only, bound to viper the way the root command binds them.
	root := NewGlanceCmd()
	for flag, value := range map[string]string{
		"selector": "app=nonexistent", "field-selector": "spec.nodeName=nowhere", "output": "yaml", "raw": "true",
	} {
		if err := root.PersistentFlags().Set(flag, value); err != nil {
			t.Fatal(err)
		}
	}
	if viper.GetString("selector") != "app=nonexistent" || viper.GetString("output") != "yaml" {
		t.Fatal("-l and -o are not bound to viper, so this test would prove nothing")
	}

	state := &TUIState{showBars: true}
	press(t, state, "b", "3") // hide the bars, sort by CPU
	want := map[string]any{"log-level": "debug", "selector": "team=web", "show-bars": false, "sort-by": sortByCPU}
	if got := savedConfig(t, path).AllSettings(); !reflect.DeepEqual(got, want) {
		t.Errorf("saved config = %v, want %v", got, want)
	}
	if viper.GetBool("show-bars") || viper.GetString("sort-by") != sortByCPU {
		t.Error("the running config did not get the new settings")
	}
}

// TestWriteSettings checks that writeSettings creates a missing file, and that
// it leaves a file alone when it cannot read or write it.
func TestWriteSettings(t *testing.T) {
	resetViper(t)
	dir := t.TempDir()
	settings := map[string]any{"show-gpu": true}

	created := filepath.Join(dir, "new", "config")
	if err := writeSettings(created, settings); err != nil {
		t.Fatal(err)
	}
	if got := savedConfig(t, created).AllSettings(); !reflect.DeepEqual(got, settings) {
		t.Errorf("new config file = %v, want %v", got, settings)
	}

	// A file that is not valid YAML keeps what it holds.
	broken := filepath.Join(dir, "broken")
	const brokenText = "selector: [unclosed\n"
	if err := os.WriteFile(broken, []byte(brokenText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeSettings(broken, settings); err == nil || !strings.Contains(err.Error(), "failed to read config file") {
		t.Errorf("unreadable file: err = %v", err)
	}
	if b, err := os.ReadFile(filepath.Clean(broken)); err != nil || string(b) != brokenText {
		t.Errorf("unreadable file was rewritten: %q, %v", b, err)
	}

	// saveSettings still changes the setting for this run.
	old := configPath
	t.Cleanup(func() { configPath = old })
	configPath = broken
	saveSettings(map[string]any{"show-node-age": true})
	if !viper.GetBool("show-node-age") {
		t.Error("saveSettings did not set show-node-age for this run")
	}
	configPath = ""
	saveSettings(map[string]any{"show-node-group": true})
	if !viper.GetBool("show-node-group") {
		t.Error("without a config file, saveSettings did not set show-node-group for this run")
	}

	if err := writeSettings(filepath.Join(broken, "config"), settings); err == nil ||
		!strings.Contains(err.Error(), "failed to create config directory") {
		t.Errorf("directory under a file: err = %v", err)
	}

	if os.Geteuid() == 0 {
		return // root can write anywhere
	}
	readOnly := filepath.Join(dir, "read-only")
	if err := os.Mkdir(readOnly, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := writeSettings(filepath.Join(readOnly, "config"), settings); err == nil ||
		!strings.Contains(err.Error(), "failed to write config file") {
		t.Errorf("read-only directory: err = %v", err)
	}
}
