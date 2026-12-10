package cmd

import (
	"bytes"
	"cmp"
	"embed"
	"encoding/csv"
	"fmt"
	"html/template"
	"io"
	"strings"
)

//go:embed templates/report.html.tmpl
var reportTemplates embed.FS

// reportRenderers maps --format values to their writers.
var reportRenderers = map[string]func(io.Writer, reportModel) error{
	"html":     renderHTMLReport,
	"markdown": renderMarkdownReport,
	"csv":      renderCSVReport,
	"json":     func(w io.Writer, m reportModel) error { return encodeIndented(w, m) },
}

// outcomeClass is the CSS class of a result.
func outcomeClass(result string) string {
	return strings.ReplaceAll(strings.ToLower(result), " ", "-")
}

// renderHTMLReport writes one self-contained page. html/template escapes every
// value for where it lands, which matters because messages quote whatever the
// evaluated target contained.
func renderHTMLReport(w io.Writer, model reportModel) error {
	tmpl, err := template.New("report.html.tmpl").
		Funcs(template.FuncMap{"class": outcomeClass, "join": strings.Join}).
		ParseFS(reportTemplates, "templates/report.html.tmpl")
	if err != nil {
		return fmt.Errorf("parsing report template: %w", err)
	}
	// Render fully first, so a template failure does not leave half a page.
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, model); err != nil {
		return fmt.Errorf("rendering report: %w", err)
	}
	_, err = w.Write(buf.Bytes())
	return err
}

// markdownCell keeps a value inside its table cell and inert: no newlines,
// column breaks, HTML or links.
var markdownCell = strings.NewReplacer(
	"\r", " ", "\n", " ", "\\", "\\\\", "|", "\\|", "`", "\\`",
	"<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]", "*", "\\*", "_", "\\_",
)

func md(value string) string {
	return markdownCell.Replace(printableText(strings.ReplaceAll(value, "\n", " ")))
}

// renderMarkdownReport writes a summary that fits a pull request comment or a
// CI job summary.
func renderMarkdownReport(w io.Writer, model reportModel) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\nOverall: **%s**\n\n", md(model.Title), model.Overall)
	b.WriteString("| Target |")
	for _, result := range outcomeOrder {
		fmt.Fprintf(&b, " %s |", result)
	}
	b.WriteString("\n| --- |" + strings.Repeat(" ---: |", len(outcomeOrder)) + "\n")
	for _, target := range model.Targets {
		fmt.Fprintf(&b, "| %s |", md(target.Name))
		for _, count := range target.Counts {
			fmt.Fprintf(&b, " %d |", count.Count)
		}
		b.WriteString("\n")
	}
	for _, target := range model.Targets {
		fmt.Fprintf(&b, "\n## %s: %s\n", md(target.Name), target.Overall)
		if target.Corrupted {
			b.WriteString("\n**Corrupted:** the run could not undo its changes to this target.\n")
		}
		if len(target.Controls) == 0 {
			b.WriteString("\nNothing to list.\n")
			continue
		}
		b.WriteString("\n| Control | Result | Message |\n| --- | --- | --- |\n")
		for _, c := range target.Controls {
			result := c.Result
			if c.Waived != "" {
				result += " (" + c.Waived + ")"
			}
			fmt.Fprintf(&b, "| %s | %s | %s |\n", md(c.Control), result, md(c.Message))
		}
	}
	if len(model.Trend) > 0 {
		b.WriteString("\n## Trend\n\n| Results written | Targets | Passed | Failed | Needs Review | Score |\n| --- | ---: | ---: | ---: | ---: | ---: |\n")
		for _, p := range model.Trend {
			fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d%% |\n", p.Written.UTC().Format("2006-01-02 15:04"), p.Targets, p.Passed, p.Failed, p.Review, p.Score)
		}
	}
	if model.Matrix != nil {
		b.WriteString("\n## Control matrix\n\n| Control |")
		for _, target := range model.Matrix.Targets {
			fmt.Fprintf(&b, " %s |", md(target))
		}
		b.WriteString("\n| --- |" + strings.Repeat(" --- |", len(model.Matrix.Targets)) + "\n")
		for _, row := range model.Matrix.Rows {
			fmt.Fprintf(&b, "| %s |", md(row.Control))
			for _, cell := range row.Cells {
				fmt.Fprintf(&b, " %s |", cmp.Or(cell.Result, "-"))
			}
			b.WriteString("\n")
		}
	}
	if len(model.Common) > 0 {
		b.WriteString("\n## Failing in more than one target\n\n")
		for _, common := range model.Common {
			fmt.Fprintf(&b, "- %s: %s\n", md(common.Control), md(strings.Join(common.Targets, ", ")))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// csvCell stops a spreadsheet from running a value as a formula.
func csvCell(value string) string {
	if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
		return "'" + value
	}
	return value
}

// renderCSVReport writes one row per assessment requirement, or per control
// when it has none, for filtering in a spreadsheet.
func renderCSVReport(w io.Writer, model reportModel) error {
	writer := csv.NewWriter(w)
	rows := [][]string{{"target", "catalog", "control", "control result", "waiver state", "requirement", "requirement result", "message", "recommendation"}}
	for _, target := range model.Targets {
		for _, c := range target.Controls {
			base := []string{target.Name, c.Catalog, c.Control, c.Result, c.Waived}
			if len(c.Assessments) == 0 {
				rows = append(rows, append(base, "", "", c.Message, ""))
				continue
			}
			for _, a := range c.Assessments {
				row := append(append([]string{}, base...), a.Requirement, a.Result, a.Message, a.Recommendation)
				rows = append(rows, row)
			}
		}
	}
	for _, row := range rows {
		for i := range row {
			row[i] = csvCell(row[i])
		}
		if err := writer.Write(row); err != nil {
			return fmt.Errorf("writing CSV: %w", err)
		}
	}
	writer.Flush()
	return writer.Error()
}
