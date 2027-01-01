/*
Copyright 2026 David Arnold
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
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jedib0t/go-pretty/v6/text"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	core "gitlab.com/davidxarnold/glance/pkg/core"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsfake "k8s.io/metrics/pkg/client/clientset/versioned/fake"
	"sigs.k8s.io/yaml"
)

// resetViper clears viper's global state before and after the test.
func resetViper(t *testing.T) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
}

// qty returns a pointer to a parsed quantity.
func qty(s string) *resource.Quantity {
	q := resource.MustParse(s)
	return &q
}

// lines splits output into its non-empty lines.
func lines(out string) []string {
	var result []string
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			result = append(result, l)
		}
	}
	return result
}

func TestParseOutputOptions(t *testing.T) {
	for _, tt := range []struct {
		name, output string
		allowed      []string
		want         string
		wantErr      string
	}{
		{"default is txt", "", staticOutputFormats, outputFormatTxt, ""},
		{"txt", "txt", staticOutputFormats, outputFormatTxt, ""},
		{"pretty", "pretty", staticOutputFormats, outputFormatPretty, ""},
		{"wide", "wide", staticOutputFormats, outputFormatWide, ""},
		{"case and spaces", " JSON ", staticOutputFormats, outputFormatJSON, ""},
		{"yaml", "yaml", staticOutputFormats, outputFormatYAML, ""},
		{"node charts", "dash", nodeOutputFormats, outputFormatDash, ""},
		{"charts are node only", "dash", staticOutputFormats, "",
			`invalid output format "dash": use one of txt, pretty, wide, json, yaml`},
		{"typo", "yml", nodeOutputFormats, "",
			`invalid output format "yml": use one of txt, pretty, wide, json, yaml, dash, pie, chart`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetViper(t)
			viper.Set("output", tt.output)
			opts, err := parseOutputOptions(nil, tt.allowed)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if opts.format != tt.want || opts.noHeaders {
				t.Errorf("opts = %+v, want format %q without noHeaders", opts, tt.want)
			}
		})
	}
}

func TestParseOutputOptionsNoHeaders(t *testing.T) {
	resetViper(t)
	viper.Set("output", "txt")

	with := &cobra.Command{}
	addNoHeadersFlag(with)
	if err := with.Flags().Set(noHeadersFlag, "true"); err != nil {
		t.Fatal(err)
	}
	if opts, err := parseOutputOptions(with, staticOutputFormats); err != nil || !opts.noHeaders {
		t.Errorf("with --no-headers: opts = %+v, err = %v", opts, err)
	}

	// Commands without the flag never print plain rows.
	if opts, err := parseOutputOptions(&cobra.Command{}, staticOutputFormats); err != nil || opts.noHeaders {
		t.Errorf("without the flag: opts = %+v, err = %v", opts, err)
	}
}

func TestOutputOptionsModes(t *testing.T) {
	for _, tt := range []struct {
		format                  string
		noHeaders               bool
		plain, structured, wide bool
		pretty                  bool
	}{
		{outputFormatTxt, false, false, false, false, false},
		{outputFormatTxt, true, true, false, false, false},
		{outputFormatPretty, true, true, false, false, true},
		{outputFormatWide, true, true, false, true, false},
		{outputFormatJSON, true, false, true, false, false},
		{outputFormatYAML, true, false, true, false, false},
		{outputFormatDash, true, false, false, false, false},
	} {
		o := outputOptions{format: tt.format, noHeaders: tt.noHeaders}
		if o.plain() != tt.plain || o.structured() != tt.structured || o.wide() != tt.wide {
			t.Errorf("%+v: plain=%v structured=%v wide=%v, want %v %v %v",
				o, o.plain(), o.structured(), o.wide(), tt.plain, tt.structured, tt.wide)
		}
		if rounded := o.tableStyle().Name == "StyleRounded"; rounded != tt.pretty {
			t.Errorf("%+v: table style %q", o, o.tableStyle().Name)
		}
	}
}

func TestWriteStructured(t *testing.T) {
	v := map[string]any{"Name": "web", "Count": 3, "Nested": map[string]any{"Items": []string{"a", "b"}}}

	var js, ym bytes.Buffer
	if err := writeStructured(&js, v, outputFormatJSON); err != nil {
		t.Fatal(err)
	}
	if err := writeStructured(&ym, v, outputFormatYAML); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(js.String(), "\n\t\"Name\": \"web\"") || !strings.HasSuffix(js.String(), "}\n") {
		t.Errorf("JSON is not tab-indented with a final newline:\n%s", js.String())
	}
	for _, want := range []string{"Name: web\n", "Count: 3\n", "Nested:\n  Items:\n  - a\n  - b\n"} {
		if !strings.Contains(ym.String(), want) {
			t.Errorf("YAML missing %q:\n%s", want, ym.String())
		}
	}

	// YAML carries the same data and field names as JSON.
	fromYAML, err := yaml.YAMLToJSON(ym.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if err := json.Unmarshal(js.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(fromYAML, &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Errorf("YAML and JSON differ:\n%v\n%v", a, b)
	}

	if err := writeStructured(io.Discard, make(chan int), outputFormatYAML); err == nil ||
		!strings.Contains(err.Error(), "failed to render yaml output") {
		t.Errorf("unencodable value: err = %v", err)
	}
}

func TestWritePlainRows(t *testing.T) {
	rows := [][]string{
		{"a", "web-1", "500m / 1", ""},
		{"longer-ns", "db\n0", text.Colors{text.FgRed}.Sprint("Failed"), "x"},
	}
	var buf bytes.Buffer
	if err := writePlainRows(&buf, rows); err != nil {
		t.Fatal(err)
	}
	want := "a           web-1   500m/1   <none>\n" +
		"longer-ns   db-0    Failed   x\n"
	if buf.String() != want {
		t.Errorf("plain rows:\n%q\nwant\n%q", buf.String(), want)
	}

	buf.Reset()
	if err := writePlainRows(&buf, nil); err != nil || buf.Len() != 0 {
		t.Errorf("no rows: %q, %v", buf.String(), err)
	}
}

func TestPlainCell(t *testing.T) {
	for in, want := range map[string]string{
		"":                                       plainEmptyCell,
		"—":                                      plainEmptyCell,
		"web-1":                                  "web-1",
		"250m / 1.0":                             "250m/1.0",
		"1m / none":                              "1m/none",
		"n/a":                                    plainUnknownCell,
		"n/a / 512.00Mi":                         plainUnknownCell + "/512.00Mi",
		statusReady + " " + nodeStatusReady:      nodeStatusReady,
		statusPending + " Partial":               "Partial",
		statusFailed + " " + nodeStatusNotReady:  nodeStatusNotReady,
		statusReady:                              statusReady, // an icon on its own stays
		"cpu no request, mem no request":         "cpu-no-request,mem-no-request",
		"3 (2 measured)":                         "3(2-measured)",
		"db\n0":                                  "db-0",
		text.Colors{text.FgRed}.Sprint("Failed"): "Failed",
	} {
		if got := plainCell(in); got != want {
			t.Errorf("plainCell(%q) = %q, want %q", in, got, want)
		}
	}
}

// assertPlainColumns checks that each plain row splits into one field per
// column, the way awk splits it.
func assertPlainColumns(t *testing.T, rows []string, columns int) {
	t.Helper()
	for _, row := range rows {
		if got := len(strings.Fields(row)); got != columns {
			t.Errorf("plain row has %d fields, want one for each of the %d columns: %q", got, columns, row)
		}
	}
}

// errWriter fails every write.
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestWriteErrorsAreReturned(t *testing.T) {
	if err := writePlainRows(errWriter{}, [][]string{{"a"}}); err == nil {
		t.Error("writePlainRows ignored a write error")
	}
	if err := writeStructured(errWriter{}, []string{"a"}, outputFormatJSON); err == nil {
		t.Error("writeStructured ignored a write error")
	}
}

// samplePodRows returns a running pod with metrics and a pending one without.
func samplePodRows() []PodSummaryRow {
	return []PodSummaryRow{
		{
			Namespace: "shop", Name: "web-1",
			CPUReq: qty("250m"), CPULimit: qty("1"), CPUUsage: qty("120m"),
			MemReq: qty("256Mi"), MemLimit: qty("512Mi"), MemUsage: qty("200Mi"),
			GPUReq: qty("1"), GPULimit: qty("1"),
			Status: "Running", Node: "node-a", QOSClass: string(v1.PodQOSBurstable),
			CreationTime: time.Now().Add(-49 * time.Hour),
		},
		{
			Namespace: "shop", Name: "pending-1",
			CPUReq: qty("0"), CPULimit: qty("0"), CPUUsage: qty("0"),
			MemReq: qty("0"), MemLimit: qty("0"), MemUsage: qty("0"),
			GPUReq: qty("0"), GPULimit: qty("0"),
			Status: "Pending", QOSClass: string(v1.PodQOSBestEffort), NoUsage: true,
		},
	}
}

func TestRenderPodsStatic(t *testing.T) {
	resetViper(t)
	render := func(opts outputOptions) string {
		t.Helper()
		var buf bytes.Buffer
		if err := renderPodsStatic(&buf, samplePodRows(), opts); err != nil {
			t.Fatalf("%+v: %v", opts, err)
		}
		return buf.String()
	}

	txt := render(outputOptions{format: outputFormatTxt})
	for _, want := range []string{headerNamespace, headerPod, headerStatus, "120m / 1.0", "n/a / 0", "┌"} {
		if !strings.Contains(txt, want) {
			t.Errorf("txt missing %q:\n%s", want, txt)
		}
	}
	for _, unwanted := range []string{headerQOS, headerGPURequests, "node-a"} {
		if strings.Contains(txt, unwanted) {
			t.Errorf("txt shows the wide column %q:\n%s", unwanted, txt)
		}
	}
	if pretty := render(outputOptions{format: outputFormatPretty}); !strings.Contains(pretty, "╭") {
		t.Errorf("pretty is not rounded:\n%s", pretty)
	}

	wide := render(outputOptions{format: outputFormatWide})
	for _, want := range []string{headerQOS, headerNode, headerAge, headerGPURequests, "Burstable", "node-a", "2d", "1 / 1"} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide missing %q:\n%s", want, wide)
		}
	}

	// --no-headers prints one plain line per pod, in the same columns.
	plain := lines(render(outputOptions{format: outputFormatWide, noHeaders: true}))
	if len(plain) != 2 {
		t.Fatalf("plain wide = %d lines, want 2:\n%s", len(plain), strings.Join(plain, "\n"))
	}
	for _, l := range plain {
		if strings.Contains(l, headerNamespace) || strings.ContainsAny(l, "│┌└") {
			t.Errorf("plain row has headers or borders: %q", l)
		}
	}
	if f := strings.Fields(plain[0]); f[0] != "shop" || f[1] != "web-1" || f[len(f)-3] != "Burstable" {
		t.Errorf("plain row fields = %q", f)
	}
	// The pending pod has no node or age.
	if f := strings.Fields(plain[1]); f[len(f)-2] != plainEmptyCell || f[len(f)-1] != plainEmptyCell {
		t.Errorf("pending row should end with %s %s: %q", plainEmptyCell, plainEmptyCell, f)
	}

	var fromJSON []map[string]any
	if err := json.Unmarshal([]byte(render(outputOptions{format: outputFormatJSON})), &fromJSON); err != nil {
		t.Fatal(err)
	}
	var fromYAML []map[string]any
	if err := yaml.Unmarshal([]byte(render(outputOptions{format: outputFormatYAML})), &fromYAML); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string][]map[string]any{"json": fromJSON, "yaml": fromYAML} {
		if len(got) != 2 || got[0]["Name"] != "web-1" || got[0]["Node"] != "node-a" ||
			got[0]["QOSClass"] != "Burstable" || got[0]["CPUReq"] != "250m" {
			t.Errorf("%s pods = %v", name, got)
		}
		if _, ok := got[0]["NoUsage"]; ok {
			t.Errorf("%s exposes NoUsage", name)
		}
		if _, ok := got[1]["Node"]; ok {
			t.Errorf("%s: pending pod has a Node field", name)
		}
	}
}

// TestRenderPodsStaticPlainFields checks that each cell of a plain pod row is
// one field, so that awk finds every column at the same position.
func TestRenderPodsStaticPlainFields(t *testing.T) {
	resetViper(t)
	var buf bytes.Buffer
	if err := renderPodsStatic(&buf, samplePodRows(), outputOptions{format: outputFormatWide, noHeaders: true}); err != nil {
		t.Fatal(err)
	}
	plain := lines(buf.String())
	header, _ := podTable(samplePodRows(), true, false, false)
	assertPlainColumns(t, plain, len(header))
	if len(plain) != 2 {
		t.Fatalf("plain rows:\n%s", buf.String())
	}
	if f := strings.Fields(plain[0]); len(f) != 11 || !reflect.DeepEqual(f[:10], []string{"shop", "web-1", "250m/1.0",
		"120m/1.0", "256.00Mi/512.00Mi", "200.00Mi/512.00Mi", "1/1", "Running", "Burstable", "node-a"}) ||
		!strings.HasPrefix(f[10], "2d") {
		t.Errorf("running pod fields = %q", f)
	}
	// The pending pod's usage is unknown, and it has no GPU.
	if f := strings.Fields(plain[1]); len(f) != 11 || f[3] != plainUnknownCell+"/0" || f[6] != plainEmptyCell {
		t.Errorf("pending pod fields = %q", f)
	}
}

// TestRenderPodsStaticUnknownUsage checks that JSON and YAML give the usage
// of a pod without metrics as null, not 0.
func TestRenderPodsStaticUnknownUsage(t *testing.T) {
	resetViper(t)
	for _, format := range []string{outputFormatJSON, outputFormatYAML} {
		var buf bytes.Buffer
		if err := renderPodsStatic(&buf, samplePodRows(), outputOptions{format: format}); err != nil {
			t.Fatal(err)
		}
		var got []map[string]any
		if err := yaml.Unmarshal(buf.Bytes(), &got); err != nil || len(got) != 2 {
			t.Fatalf("%s: %v\n%s", format, err, buf.String())
		}
		if got[0]["CPUUsage"] != "120m" || got[0]["MemUsage"] != "200Mi" {
			t.Errorf("%s: usage = %v, %v", format, got[0]["CPUUsage"], got[0]["MemUsage"])
		}
		if v, ok := got[1]["CPUUsage"]; !ok || v != nil || got[1]["MemUsage"] != nil {
			t.Errorf("%s: unknown usage = %v, %v, want null", format, got[1]["CPUUsage"], got[1]["MemUsage"])
		}
	}
}

// TestPodSummaryRowJSON checks that only unknown usage is null: a pod that
// has finished keeps its zero usage, and marshaling leaves the row as it was.
func TestPodSummaryRowJSON(t *testing.T) {
	row := PodSummaryRow{Name: "done", CPUUsage: qty("0"), MemUsage: qty("0"), Status: "Completed"}
	b, err := json.Marshal(row)
	if err != nil || !strings.Contains(string(b), `"CPUUsage":"0"`) || !strings.Contains(string(b), `"MemUsage":"0"`) {
		t.Errorf("finished pod = %s, %v", b, err)
	}
	row.NoUsage = true
	b, err = json.Marshal(&row)
	if err != nil || !strings.Contains(string(b), `"CPUUsage":null`) || !strings.Contains(string(b), `"MemUsage":null`) ||
		!strings.Contains(string(b), `"Name":"done"`) {
		t.Errorf("pod without metrics = %s, %v", b, err)
	}
	if row.CPUUsage == nil || row.MemUsage == nil {
		t.Error("marshaling cleared the row's usage")
	}
}

func TestRenderPodsStaticGPUColumnFlag(t *testing.T) {
	resetViper(t)
	viper.Set("show-gpu", true)
	var buf bytes.Buffer
	if err := renderPodsStatic(&buf, samplePodRows(), outputOptions{format: outputFormatTxt}); err != nil {
		t.Fatal(err)
	}
	if out := buf.String(); !strings.Contains(out, headerGPURequests) || !strings.Contains(out, "—") {
		t.Errorf("--show-gpu txt should show the GPU column:\n%s", out)
	}
}

// sampleDeploymentRows returns a healthy deployment and a partly ready one.
func sampleDeploymentRows() []DeploymentSummaryRow {
	return []DeploymentSummaryRow{
		{
			Namespace: "shop", Name: "web", Replicas: 3, Ready: 3, Available: 3,
			CPUReq: qty("750m"), CPULimit: qty("3"), MemReq: qty("768Mi"), MemLimit: qty("1536Mi"),
			GPUReq: qty("0"), GPULimit: qty("0"), Status: statusReady + " " + nodeStatusReady,
			CreationTime: time.Now().Add(-3 * time.Hour),
		},
		{
			Namespace: "shop", Name: "train", Replicas: 2, Ready: 1, Available: 1,
			CPUReq: qty("4"), CPULimit: qty("8"), MemReq: qty("16Gi"), MemLimit: qty("32Gi"),
			GPUReq: qty("2"), GPULimit: qty("2"), Status: statusPending + " Partial",
		},
	}
}

func TestRenderDeploymentsStatic(t *testing.T) {
	resetViper(t)
	render := func(opts outputOptions) string {
		t.Helper()
		var buf bytes.Buffer
		if err := renderDeploymentsStatic(&buf, sampleDeploymentRows(), opts); err != nil {
			t.Fatalf("%+v: %v", opts, err)
		}
		return buf.String()
	}

	txt := render(outputOptions{format: outputFormatTxt})
	for _, want := range []string{headerDeployment, "REPLICAS", "750m / 3.0", "16.00Gi / 32.00Gi"} {
		if !strings.Contains(txt, want) {
			t.Errorf("txt missing %q:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, headerAge) || strings.Contains(txt, headerGPURequests) {
		t.Errorf("txt shows wide columns:\n%s", txt)
	}

	wide := render(outputOptions{format: outputFormatWide})
	for _, want := range []string{headerAge, headerGPURequests, "2 / 2", "3h"} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide missing %q:\n%s", want, wide)
		}
	}

	plain := lines(render(outputOptions{format: outputFormatTxt, noHeaders: true}))
	if len(plain) != 2 || strings.Fields(plain[0])[1] != "web" || strings.Contains(plain[0], "REPLICAS") {
		t.Errorf("plain deployments:\n%s", strings.Join(plain, "\n"))
	}
	// Status prints without its icon, so it is one field like the others.
	header, _ := deploymentTable(sampleDeploymentRows(), false, false, false)
	assertPlainColumns(t, plain, len(header))
	if web, train := strings.Fields(plain[0]), strings.Fields(plain[1]); web[2] != nodeStatusReady || train[2] != "Partial" ||
		web[3] != "750m/3.0" {
		t.Errorf("plain statuses and CPU: %q, %q", web, train)
	}
	plainWide := lines(render(outputOptions{format: outputFormatWide, noHeaders: true}))
	header, _ = deploymentTable(sampleDeploymentRows(), true, false, false)
	assertPlainColumns(t, plainWide, len(header))
	if web, train := strings.Fields(plainWide[0]), strings.Fields(plainWide[1]); web[5] != plainEmptyCell || train[5] != "2/2" ||
		web[len(web)-1] != "3h" || train[len(train)-1] != plainEmptyCell {
		t.Errorf("plain wide GPU and age: %q, %q", web, train)
	}

	var got []map[string]any
	if err := yaml.Unmarshal([]byte(render(outputOptions{format: outputFormatYAML})), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1]["Name"] != "train" || got[1]["GPUReq"] != "2" {
		t.Errorf("yaml deployments = %v", got)
	}
}

func TestParseStaticSort(t *testing.T) {
	for in, want := range map[string]staticSort{
		"": staticSortNamespace, "namespace": staticSortNamespace, "ns": staticSortNamespace,
		"name": staticSortName, "CPU": staticSortCPU, "memory": staticSortMemory, "mem": staticSortMemory,
		"status": staticSortStatus,
	} {
		if got, err := parseStaticSort(in); err != nil || got != want {
			t.Errorf("parseStaticSort(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := parseStaticSort("age"); err == nil ||
		err.Error() != `invalid --sort-by "age": use namespace, name, cpu, memory, or status` {
		t.Errorf("parseStaticSort(age) error = %v", err)
	}
}

// sortFixturePods returns pods in several namespaces and states: a busy and
// a quiet running pod, a completed one, a pending one without metrics, and a
// failing one.
func sortFixturePods() []PodSummaryRow {
	row := func(ns, name, status string, cpu, mem string, noUsage bool) PodSummaryRow {
		return PodSummaryRow{Namespace: ns, Name: name, Status: status,
			CPUUsage: qty(cpu), MemUsage: qty(mem), NoUsage: noUsage}
	}
	return []PodSummaryRow{
		row("b", "web-1", "Running", "300m", "200Mi", false),
		row("a", "db-0", "Running", "1500m", "3Gi", false),
		row("b", "batch-x", "Pending", "0", "0", true),
		row("a", "job-done", podStatusCompleted, "0", "0", false),
		row("c", "api-1", "CrashLoopBackOff", "10m", "64Mi", false),
	}
}

func TestSortPodRows(t *testing.T) {
	for by, want := range map[staticSort][]string{
		staticSortNamespace: {"a/db-0", "a/job-done", "b/batch-x", "b/web-1", "c/api-1"},
		staticSortName:      {"c/api-1", "b/batch-x", "a/db-0", "a/job-done", "b/web-1"},
		// Pods without metrics sort after every measured pod.
		staticSortCPU:    {"a/db-0", "b/web-1", "c/api-1", "a/job-done", "b/batch-x"},
		staticSortMemory: {"a/db-0", "b/web-1", "c/api-1", "a/job-done", "b/batch-x"},
		// Unhealthy pods first; completed pods are healthy.
		staticSortStatus: {"c/api-1", "b/batch-x", "a/db-0", "b/web-1", "a/job-done"},
	} {
		rows := sortFixturePods()
		sortPodRows(rows, by)
		got := make([]string, len(rows))
		for i, r := range rows {
			got[i] = r.Namespace + "/" + r.Name
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("sort by %s = %v, want %v", by, got, want)
		}
	}
}

func TestSortDeploymentRows(t *testing.T) {
	rows := func() []DeploymentSummaryRow {
		return []DeploymentSummaryRow{
			{Namespace: "b", Name: "web", Replicas: 3, Ready: 3, CPUReq: qty("750m"), MemReq: qty("768Mi")},
			{Namespace: "a", Name: "train", Replicas: 2, Ready: 1, CPUReq: qty("4"), MemReq: qty("512Mi")},
			{Namespace: "a", Name: "cache", Replicas: 1, Ready: 1, CPUReq: qty("100m"), MemReq: qty("8Gi")},
			{Namespace: "c", Name: "idle", Replicas: 0, Ready: 0, CPUReq: nil, MemReq: nil},
		}
	}
	for by, want := range map[staticSort][]string{
		staticSortNamespace: {"a/cache", "a/train", "b/web", "c/idle"},
		staticSortName:      {"a/cache", "c/idle", "a/train", "b/web"},
		staticSortCPU:       {"a/train", "b/web", "a/cache", "c/idle"},
		staticSortMemory:    {"a/cache", "b/web", "a/train", "c/idle"},
		// Scaled to zero counts as healthy: nothing is missing.
		staticSortStatus: {"a/train", "b/web", "a/cache", "c/idle"},
	} {
		r := rows()
		sortDeploymentRows(r, by)
		got := make([]string, len(r))
		for i := range r {
			got[i] = r[i].Namespace + "/" + r[i].Name
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("sort by %s = %v, want %v", by, got, want)
		}
	}
}

// fakePod returns a pod with one container's requests and limits.
func fakePod(ns, name, node string, labels map[string]string, req, lim v1.ResourceList) *v1.Pod {
	return &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: labels},
		Spec: v1.PodSpec{NodeName: node, Containers: []v1.Container{{
			Name: "app", Resources: v1.ResourceRequirements{Requests: req, Limits: lim},
		}}},
		Status: v1.PodStatus{Phase: v1.PodRunning, QOSClass: v1.PodQOSBurstable},
	}
}

func TestRunPods(t *testing.T) {
	resetViper(t)
	cpuMem := func(cpu, mem string) v1.ResourceList {
		return v1.ResourceList{v1.ResourceCPU: resource.MustParse(cpu), v1.ResourceMemory: resource.MustParse(mem)}
	}
	client := fake.NewClientset(
		fakePod("a", "web-1", "n1", map[string]string{"app": "web"}, cpuMem("250m", "256Mi"), cpuMem("1", "512Mi")),
		fakePod("a", "db-0", "n2", map[string]string{"app": "db"}, cpuMem("2", "4Gi"), cpuMem("2", "4Gi")),
		fakePod("b", "worker-1", "n1", map[string]string{"app": "worker"}, cpuMem("500m", "1Gi"), nil),
	)
	usage := func(ns, name, cpu, mem string) metricsv1beta1.PodMetrics {
		return metricsv1beta1.PodMetrics{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Containers: []metricsv1beta1.ContainerMetrics{{Name: "app", Usage: cpuMem(cpu, mem)}},
		}
	}
	metrics := metricsfake.NewSimpleClientset()
	metrics.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, &metricsv1beta1.PodMetricsList{Items: []metricsv1beta1.PodMetrics{
			usage("a", "web-1", "900m", "300Mi"), usage("a", "db-0", "100m", "3Gi"),
		}}, nil
	})

	run := func(order staticSort, opts outputOptions) []string {
		t.Helper()
		var buf bytes.Buffer
		if err := runPods(context.Background(), &buf, client, metrics, "", order, opts); err != nil {
			t.Fatal(err)
		}
		return lines(buf.String())
	}

	// worker-1 has no metrics, so it sorts last and its usage is unknown.
	got := run(staticSortCPU, outputOptions{format: outputFormatTxt, noHeaders: true})
	if len(got) != 3 || strings.Fields(got[0])[1] != "web-1" || strings.Fields(got[1])[1] != "db-0" ||
		strings.Fields(got[2])[3] != plainUnknownCell+"/0" {
		t.Errorf("pods by cpu:\n%s", strings.Join(got, "\n"))
	}
	if got := run(staticSortMemory, outputOptions{format: outputFormatTxt, noHeaders: true}); strings.Fields(got[0])[1] != "db-0" {
		t.Errorf("pods by memory:\n%s", strings.Join(got, "\n"))
	}

	viper.Set("selector", "app=db")
	if got := run(staticSortNamespace, outputOptions{format: outputFormatWide, noHeaders: true}); len(got) != 1 ||
		!strings.Contains(got[0], "db-0") || !strings.Contains(got[0], "n2") {
		t.Errorf("selector app=db, wide:\n%s", strings.Join(got, "\n"))
	}

	viper.Set("selector", "app in (")
	if err := runPods(context.Background(), io.Discard, client, metrics, "", staticSortNamespace,
		outputOptions{format: outputFormatTxt}); err == nil || !strings.Contains(err.Error(), "invalid label selector") {
		t.Errorf("bad selector: err = %v", err)
	}
	viper.Set("selector", "")

	failing := fake.NewClientset()
	failing.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("boom")
	})
	if err := runPods(context.Background(), io.Discard, failing, nil, "", staticSortNamespace,
		outputOptions{format: outputFormatTxt}); err == nil || !strings.Contains(err.Error(), "failed to collect pod stats: boom") {
		t.Errorf("list failure: err = %v", err)
	}
}

func TestRunDeployments(t *testing.T) {
	resetViper(t)
	deployment := func(ns, name string, replicas, ready int32, cpu, mem string) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name},
			Spec: appsv1.DeploymentSpec{Replicas: &replicas, Template: v1.PodTemplateSpec{Spec: v1.PodSpec{
				Containers: []v1.Container{{Name: "app", Resources: v1.ResourceRequirements{Requests: v1.ResourceList{
					v1.ResourceCPU: resource.MustParse(cpu), v1.ResourceMemory: resource.MustParse(mem),
				}}}},
			}}},
			Status: appsv1.DeploymentStatus{ReadyReplicas: ready, AvailableReplicas: ready},
		}
	}
	client := fake.NewClientset(
		deployment("a", "web", 3, 3, "250m", "256Mi"),
		deployment("a", "cache", 1, 1, "100m", "8Gi"),
		deployment("b", "broken", 2, 0, "1", "1Gi"),
	)

	var buf bytes.Buffer
	if err := runDeployments(context.Background(), &buf, client, "", staticSortStatus,
		outputOptions{format: outputFormatTxt, noHeaders: true}); err != nil {
		t.Fatal(err)
	}
	got := lines(buf.String())
	if len(got) != 3 || strings.Fields(got[0])[1] != "broken" {
		t.Errorf("deployments by status:\n%s", buf.String())
	}

	buf.Reset()
	if err := runDeployments(context.Background(), &buf, client, "a", staticSortMemory,
		outputOptions{format: outputFormatJSON}); err != nil {
		t.Fatal(err)
	}
	var rows []DeploymentSummaryRow
	if err := json.Unmarshal(buf.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Name != "cache" || rows[1].Name != "web" {
		t.Errorf("namespace a by memory = %+v", rows)
	}

	failing := fake.NewClientset()
	failing.PrependReactor("list", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("boom")
	})
	if err := runDeployments(context.Background(), io.Discard, failing, "", staticSortNamespace,
		outputOptions{format: outputFormatTxt}); err == nil || !strings.Contains(err.Error(), "failed to collect deployment stats") {
		t.Errorf("list failure: err = %v", err)
	}
}

// labeledNodes returns an EKS node with group, region, instance type and
// capacity labels, and a node whose provider ID has no "provider:" prefix.
func labeledNodes() []v1.Node {
	res := v1.ResourceList{v1.ResourceCPU: resource.MustParse("4"), v1.ResourceMemory: resource.MustParse("16Gi")}
	ready := []v1.NodeCondition{{Type: v1.NodeReady, Status: v1.ConditionTrue}}
	return []v1.Node{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "ip-10-0-0-1", Labels: map[string]string{
				"eks.amazonaws.com/nodegroup":    "general",
				labelRegion:                      "us-east-1",
				labelInstanceType:                "m5.large",
				"eks.amazonaws.com/capacityType": "SPOT",
			}, CreationTimestamp: metav1.NewTime(time.Now().Add(-26 * time.Hour))},
			Spec: v1.NodeSpec{ProviderID: "aws:///us-east-1a/i-0abc"},
			Status: v1.NodeStatus{Conditions: ready, Allocatable: res, Capacity: res,
				NodeInfo: v1.NodeSystemInfo{KubeletVersion: "v1.35.0"}},
		},
		{
			ObjectMeta: metav1.ObjectMeta{Name: "kwok-1"},
			Spec:       v1.NodeSpec{ProviderID: "kwok-1"},
			Status:     v1.NodeStatus{Conditions: ready, Allocatable: res, Capacity: res},
		},
	}
}

// labeledSnapshot aggregates labeledNodes as the static node view does.
func labeledSnapshot(t *testing.T) (*NodeMap, *Totals) {
	t.Helper()
	nodes := labeledNodes()
	nm, totals, err := core.ComputeNodeSnapshot(nodes, nil, nil, core.NodeSnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range nodes {
		applyNodeMetadata(&nodes[i], nm[nodes[i].Name])
	}
	return &nm, &totals
}

func TestRenderNodeFormats(t *testing.T) {
	resetViper(t)
	nm, totals := labeledSnapshot(t)
	run := func(opts outputOptions) string {
		t.Helper()
		var err error
		out := captureOutput(func() { err = render(nm, totals, opts) })
		if err != nil {
			t.Fatalf("%+v: %v", opts, err)
		}
		return out
	}

	wide := run(outputOptions{format: outputFormatWide})
	for _, want := range []string{
		"VERSION", headerAge, "GROUP", "PROVIDER", "REGION", "INSTANCE TYPE", "CAPACITY", headerGPUModel,
		"v1.35.0", "1d", "general", "AWS", "us-east-1", "m5.large", "SPOT", "TOTALS", "CLUSTER CAPACITY",
	} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide missing %q:\n%s", want, wide)
		}
	}
	// Without -o wide, the optional columns stay hidden.
	if txt := run(outputOptions{format: outputFormatTxt}); strings.Contains(txt, "PROVIDER") || strings.Contains(txt, "GROUP") {
		t.Errorf("txt shows optional columns:\n%s", txt)
	}

	for _, format := range []string{outputFormatTxt, outputFormatPretty, outputFormatWide} {
		plain := lines(run(outputOptions{format: format, noHeaders: true}))
		if len(plain) != 2 {
			t.Fatalf("%s --no-headers = %d lines, want 2:\n%s", format, len(plain), strings.Join(plain, "\n"))
		}
		joined := strings.Join(plain, "\n")
		for _, unwanted := range []string{"TOTALS", "CLUSTER", "NODE", "===", "│", "\x1b["} {
			if strings.Contains(joined, unwanted) {
				t.Errorf("%s --no-headers contains %q:\n%s", format, unwanted, joined)
			}
		}
		if f := strings.Fields(plain[0]); f[0] != "ip-10-0-0-1" || f[1] != nodeStatusReady {
			t.Errorf("%s --no-headers first row = %q", format, f)
		}
		if format == outputFormatWide && (!strings.Contains(plain[0], "general") || !strings.Contains(plain[1], plainEmptyCell)) {
			t.Errorf("wide --no-headers should show the group and %s:\n%s", plainEmptyCell, joined)
		}
	}

	var fromYAML struct {
		Nodes map[string]map[string]any
	}
	if err := yaml.Unmarshal([]byte(run(outputOptions{format: outputFormatYAML})), &fromYAML); err != nil {
		t.Fatal(err)
	}
	if n := fromYAML.Nodes["ip-10-0-0-1"]; n["NodeGroup"] != "general" || n["InstanceType"] != "m5.large" {
		t.Errorf("yaml node = %v", n)
	}
	var fromJSON core.Snapshot
	if err := json.Unmarshal([]byte(run(outputOptions{format: outputFormatJSON})), &fromJSON); err != nil {
		t.Fatal(err)
	}
	if len(fromJSON.Nodes) != 2 || fromJSON.Nodes["ip-10-0-0-1"].Region != "us-east-1" {
		t.Errorf("json nodes = %+v", fromJSON.Nodes)
	}

	// The provider ID without a prefix must not break the pretty header.
	if pretty := run(outputOptions{format: outputFormatPretty}); !strings.Contains(pretty, "CLUSTER TOTALS") {
		t.Errorf("pretty output:\n%s", pretty)
	}

	if err := render(nm, totals, outputOptions{format: outputFormatChart}); err == nil {
		t.Error("chart should report that it is not implemented")
	}
}

func TestApplyNodeMetadata(t *testing.T) {
	for _, tt := range []struct {
		name   string
		labels map[string]string
		want   NodeStats
	}{
		{"no labels", nil, NodeStats{}},
		{"eks", map[string]string{
			"eks.amazonaws.com/nodegroup": "general", labelRegion: "us-east-1",
			labelInstanceType: "m5.large", "eks.amazonaws.com/capacityType": "on_demand",
		}, NodeStats{NodeGroup: "general", Region: "us-east-1", InstanceType: "m5.large", CapacityType: "ON_DEMAND"}},
		{"gke spot with beta instance type", map[string]string{
			"cloud.google.com/gke-nodepool": "pool-1", "cloud.google.com/gke-spot": "true",
			labelInstanceTypeBeta: "e2-standard-4",
		}, NodeStats{NodeGroup: "pool-1", InstanceType: "e2-standard-4", CapacityType: "SPOT"}},
		{"fargate", map[string]string{labelEKSFargateProfile: "default"},
			NodeStats{FargateProfile: "default", CapacityType: capacityTypeFargate}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got NodeStats
			node := &v1.Node{ObjectMeta: metav1.ObjectMeta{Labels: tt.labels}}
			if tt.labels != nil {
				node.Spec.ProviderID = "aws:///us-east-1a/i-0abc"
				tt.want.ProviderID = node.Spec.ProviderID
			}
			applyNodeMetadata(node, &got)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	// Nodes missing from the snapshot are skipped.
	applyNodeMetadata(&v1.Node{}, nil)
	applyNodeMetadata(nil, &NodeStats{})
}

func TestFormatGPURequestsAndAge(t *testing.T) {
	for _, tt := range []struct {
		req, limit *resource.Quantity
		want       string
	}{
		{nil, nil, "—"},
		{qty("0"), qty("0"), "—"},
		{qty("2"), qty("2"), "2 / 2"},
		{qty("1"), nil, "1 / 0"},
	} {
		if got := formatGPURequests(tt.req, tt.limit); got != tt.want {
			t.Errorf("formatGPURequests(%v, %v) = %q, want %q", tt.req, tt.limit, got, tt.want)
		}
	}
	if got := formatCreationAge(time.Time{}); got != "" {
		t.Errorf("zero time age = %q, want empty", got)
	}
	if got := formatCreationAge(time.Now().Add(-30 * time.Minute)); got != "30m" {
		t.Errorf("age = %q, want 30m", got)
	}
}

func TestRenderEfficiencyReportPlainAndYAML(t *testing.T) {
	resetViper(t)
	lister, metrics := efficiencyFixture()
	report, err := collectEfficiencyReport(context.Background(), lister, metrics, "ns", core.GroupByWorkload)
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := renderEfficiencyReport(&buf, &report, outputOptions{format: outputFormatTxt, noHeaders: true}); err != nil {
		t.Fatal(err)
	}
	got := lines(buf.String())
	if len(got) != len(report.Rows) || strings.Contains(buf.String(), "TOTAL") ||
		strings.Contains(buf.String(), "have no metrics") || !strings.HasPrefix(got[0], "ns ") {
		t.Errorf("plain efficiency rows:\n%s", buf.String())
	}
	// A measured workload and an unmeasured one with findings still split into
	// the same columns.
	assertPlainColumns(t, got, 2+len(efficiencyColumns(core.GroupByWorkload)))

	buf.Reset()
	if err := renderEfficiencyReport(&buf, &report, outputOptions{format: outputFormatYAML}); err != nil {
		t.Fatal(err)
	}
	var fromYAML map[string]any
	if err := yaml.Unmarshal(buf.Bytes(), &fromYAML); err != nil || fromYAML["GroupBy"] != string(core.GroupByWorkload) {
		t.Errorf("yaml efficiency = %v, %v", fromYAML, err)
	}

	// With no rows, plain output prints nothing at all.
	buf.Reset()
	empty := core.EfficiencyReport{GroupBy: core.GroupByPod}
	if err := renderEfficiencyReport(&buf, &empty, outputOptions{format: outputFormatTxt, noHeaders: true}); err != nil || buf.Len() != 0 {
		t.Errorf("empty plain report = %q, %v", buf.String(), err)
	}
}

func TestRenderGPUReportYAMLAndWide(t *testing.T) {
	resetViper(t)
	client := fake.NewClientset(gpuTestNode("l4-a", 2), gpuTestPod("serve", "l4-a", 1))
	report, err := collectGPUReport(context.Background(), apiLister{client: client})
	if err != nil {
		t.Fatal(err)
	}

	var ym, wide, txt bytes.Buffer
	if err := renderGPUReport(&ym, &report, outputOptions{format: outputFormatYAML}); err != nil {
		t.Fatal(err)
	}
	var fromYAML core.GPUReport
	if err := yaml.Unmarshal(ym.Bytes(), &fromYAML); err != nil || len(fromYAML.Nodes) != 1 {
		t.Errorf("yaml gpu report = %+v, %v\n%s", fromYAML, err, ym.String())
	}

	if err := renderGPUReport(&wide, &report, outputOptions{format: outputFormatWide}); err != nil {
		t.Fatal(err)
	}
	if err := renderGPUReport(&txt, &report, outputOptions{format: outputFormatTxt}); err != nil {
		t.Fatal(err)
	}
	if wide.String() != txt.String() {
		t.Errorf("wide differs from txt:\n%s\n%s", wide.String(), txt.String())
	}
}

// unreachableKubeconfig writes a kubeconfig for a server that refuses
// connections, so that a command fails fast if it contacts the cluster.
func unreachableKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	const kubeconfig = `apiVersion: v1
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
	if err := os.WriteFile(path, []byte(kubeconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Bad output flags must fail before glance contacts the cluster; the
// kubeconfig points at a closed port, so reaching it would fail differently.
func TestCommandsRejectBadFlagsBeforeConnecting(t *testing.T) {
	kubeconfig := unreachableKubeconfig(t)
	config := filepath.Join(t.TempDir(), "config")
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"-o", "bogus"}, `invalid output format "bogus"`},
		{[]string{"-o", "yml"}, `invalid output format "yml"`},
		{[]string{"pods", "-o", "dash"}, `invalid output format "dash"`},
		{[]string{"deployments", "-o", "bogus"}, "invalid output format"},
		{[]string{"gpus", "-o", "bogus"}, "invalid output format"},
		{[]string{"efficiency", "-o", "bogus"}, "invalid output format"},
		{[]string{"pods", "--sort-by", "age"}, `invalid --sort-by "age"`},
		{[]string{"deployments", "--sort-by", "bogus"}, "invalid --sort-by"},
		{[]string{"gpus", "--no-headers"}, "unknown flag: --no-headers"},
		{[]string{"pods", "web-1"}, `unknown command "web-1"`},
		{[]string{"gpus", "extra"}, `unknown command "extra"`},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			resetViper(t)
			cmd := NewGlanceCmd()
			cmd.SetArgs(append(tt.args, "--kubeconfig", kubeconfig, "--config", config, "--request-timeout", "2s"))
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

// Valid output flags get past the checks and only fail on the unreachable
// cluster.
func TestCommandsAcceptOutputFlags(t *testing.T) {
	kubeconfig := unreachableKubeconfig(t)
	config := filepath.Join(t.TempDir(), "config")
	for _, args := range [][]string{
		{"-o", "wide", "--no-headers"},
		{"-o", "YAML"},
		{"pods", "-o", "yaml", "--sort-by", "cpu", "--no-headers", "-A"},
		{"deployments", "-o", "wide", "--sort-by", "status"},
		{"efficiency", "-o", "yaml", "--no-headers"},
		{"gpus", "-o", "wide"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			resetViper(t)
			cmd := NewGlanceCmd()
			cmd.SetArgs(append(args, "--kubeconfig", kubeconfig, "--config", config, "--request-timeout", "2s"))
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)
			err := cmd.Execute()
			if err == nil {
				t.Fatal("expected the unreachable cluster to fail the command")
			}
			if strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "unknown") {
				t.Fatalf("valid flags were rejected: %v", err)
			}
		})
	}
}
