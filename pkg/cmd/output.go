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
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	pt "github.com/jedib0t/go-pretty/v6/table"
	"github.com/jedib0t/go-pretty/v6/text"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"sigs.k8s.io/yaml"
)

// Output formats accepted by -o.
const (
	outputFormatTxt    = "txt"
	outputFormatPretty = "pretty"
	outputFormatWide   = "wide"
	outputFormatJSON   = "json"
	outputFormatYAML   = "yaml"
	outputFormatDash   = "dash"
	outputFormatPie    = "pie"
	outputFormatChart  = "chart"
)

// staticOutputFormats are the -o values every static view accepts.
var staticOutputFormats = []string{
	outputFormatTxt, outputFormatPretty, outputFormatWide, outputFormatJSON, outputFormatYAML,
}

// nodeOutputFormats adds the node view's terminal charts to staticOutputFormats.
var nodeOutputFormats = append(slices.Clone(staticOutputFormats),
	outputFormatDash, outputFormatPie, outputFormatChart)

// noHeadersFlag is kubectl's flag for printing table rows only.
const noHeadersFlag = "no-headers"

// outputOptions holds how a static view prints its result.
type outputOptions struct {
	// format is the -o value, lowercased.
	format string
	// noHeaders prints only the rows of a table, for scripts.
	noHeaders bool
}

// structured reports whether the output is JSON or YAML.
func (o outputOptions) structured() bool {
	return o.format == outputFormatJSON || o.format == outputFormatYAML
}

// wide reports whether tables show every optional column.
func (o outputOptions) wide() bool {
	return o.format == outputFormatWide
}

// plain reports whether a table prints as bare rows (--no-headers). Like
// kubectl, JSON and YAML ignore the flag; so do the terminal charts.
func (o outputOptions) plain() bool {
	if !o.noHeaders {
		return false
	}
	switch o.format {
	case outputFormatTxt, outputFormatPretty, outputFormatWide:
		return true
	}
	return false
}

// tableStyle returns rounded borders for pretty and light lines otherwise.
func (o outputOptions) tableStyle() pt.Style {
	if o.format == outputFormatPretty {
		return pt.StyleRounded
	}
	return pt.StyleLight
}

// parseOutputOptions reads -o, which may also come from the config file or
// the environment, and --no-headers when cmd has that flag, and checks that
// the format is one of allowed. Commands call it before contacting the
// cluster, so a typo fails fast instead of falling back to another format.
func parseOutputOptions(cmd *cobra.Command, allowed []string) (outputOptions, error) {
	raw := viper.GetString("output")
	format := strings.ToLower(strings.TrimSpace(raw))
	if format == "" {
		format = outputFormatTxt
	}
	if !slices.Contains(allowed, format) {
		return outputOptions{}, fmt.Errorf("invalid output format %q: use one of %s",
			raw, strings.Join(allowed, ", "))
	}

	opts := outputOptions{format: format}
	if cmd != nil && cmd.Flags().Lookup(noHeadersFlag) != nil {
		noHeaders, err := cmd.Flags().GetBool(noHeadersFlag)
		if err != nil {
			return outputOptions{}, err
		}
		opts.noHeaders = noHeaders
	}
	return opts, nil
}

// showRawValues reports whether --raw (or its alias --exact) asks for
// Kubernetes quantities such as 1500m instead of rounded values.
func showRawValues() bool {
	return viper.GetBool("show-raw") || viper.GetBool("exact")
}

// addNoHeadersFlag adds kubectl's --no-headers flag to cmd. It is read from
// the command rather than viper, since several commands define it.
func addNoHeadersFlag(cmd *cobra.Command) {
	cmd.Flags().Bool(noHeadersFlag, false,
		"Print only the table rows, without title, headers, borders or totals "+
			"(for scripts; applies to txt, pretty and wide output)")
}

// writeStructured writes v as tab-indented JSON, or as YAML with the same
// field names.
func writeStructured(w io.Writer, v any, format string) error {
	b, err := json.MarshalIndent(v, "", "\t")
	if err != nil {
		return fmt.Errorf("failed to render %s output: %w", format, err)
	}
	if format == outputFormatYAML {
		if b, err = yaml.JSONToYAML(b); err != nil {
			return fmt.Errorf("failed to render yaml output: %w", err)
		}
		_, err = w.Write(b)
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

// Placeholders in plain rows, as kubectl prints them: plainEmptyCell for an
// empty cell (or the tables' "—"), and plainUnknownCell for usage that is
// unknown because no metrics were reported (the tables' "n/a"), as in
// kubectl top.
const (
	plainEmptyCell   = "<none>"
	plainUnknownCell = "<unknown>"
)

// plainStatusIcons are the status icons that plain rows leave out, so that
// "✓ Ready" prints as Ready.
var plainStatusIcons = map[string]bool{
	statusReady: true, statusNotReady: true, statusRunning: true, statusPending: true, statusFailed: true,
}

// plainCellJoins closes up a table cell's words around "/", "," and "(".
var plainCellJoins = strings.NewReplacer(" / ", "/", ", ", ",", " (", "(")

// plainCell turns a table cell into a single field, so that awk and cut find
// every column of a plain row at the same position. Colors and a status icon
// are removed, "250m / 1.0" becomes 250m/1.0, placeholders become
// plainEmptyCell and plainUnknownCell, and any words left are joined with
// hyphens: "cpu no request, mem no request" becomes
// cpu-no-request,mem-no-request.
func plainCell(c string) string {
	words := strings.Fields(text.StripEscape(c))
	if len(words) > 1 && plainStatusIcons[words[0]] {
		words = words[1:]
	}
	for i, w := range words {
		switch w {
		case "—":
			words[i] = plainEmptyCell
		case usageNA:
			words[i] = plainUnknownCell
		}
	}
	joined := plainCellJoins.Replace(strings.Join(words, " "))
	return cmp.Or(strings.ReplaceAll(joined, " ", "-"), plainEmptyCell)
}

// writePlainRows writes rows as space-aligned columns without borders, the
// way kubectl prints tables with --no-headers. Each cell is one field (see
// plainCell), so every row has as many fields as the table has columns.
func writePlainRows(w io.Writer, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 8, 3, ' ', 0)
	for _, row := range rows {
		cells := make([]string, len(row))
		for i, c := range row {
			cells[i] = plainCell(c)
		}
		if _, err := fmt.Fprintln(tw, strings.Join(cells, "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// writeTable prints a header and rows in the format's table style, or only
// the rows as plain text with --no-headers.
func writeTable(w io.Writer, header []string, rows [][]string, opts outputOptions) error {
	if opts.plain() {
		return writePlainRows(w, rows)
	}
	t := pt.NewWriter()
	t.SetOutputMirror(w)
	t.SetStyle(opts.tableStyle())
	t.AppendHeader(tableRow(header))
	for _, r := range rows {
		t.AppendRow(tableRow(r))
	}
	t.Render()
	return nil
}

// tableRow converts cells to a go-pretty row.
func tableRow(cells []string) pt.Row {
	row := make(pt.Row, len(cells))
	for i, c := range cells {
		row[i] = c
	}
	return row
}
