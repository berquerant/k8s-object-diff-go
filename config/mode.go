package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"text/template"

	sprig "github.com/Masterminds/sprig/v3"
	"github.com/berquerant/k8s-object-diff-go/internal"
)

type diffPrinter struct {
	mode                 OutMode
	pairs                []*internal.ObjectPair
	differ               internal.Differ
	objectDiffer         internal.ObjectDiffer
	marshaler            internal.Marshaler
	diffContext          int
	color                bool
	left                 string
	right                string
	out                  io.Writer
	verbose              bool
	markdownHeadingLevel uint
	markdownTitle        string
	template             string
	allowTemplateFile    bool
}

func (p *diffPrinter) print(ctx context.Context) error {
	switch p.mode {
	case OutModeID:
		return p.printObjectIDDiff(ctx)
	case OutModeIDList:
		return p.printObjectIDList()
	case OutModeYaml:
		return p.printYamlDiff(ctx)
	case OutModeMarkdown:
		return p.printMarkdownDiff(ctx)
	case OutModeTemplate:
		return p.printTemplateDiff(ctx)
	default:
		return p.printTextDiff(ctx)
	}
}

func (diffPrinter) describeDiffType(diffType internal.DiffType) string {
	switch diffType {
	case internal.DiffTypeUnchange:
		return "no changes"
	case internal.DiffTypeAdd:
		return "created"
	case internal.DiffTypeChange:
		return "updated"
	case internal.DiffTypeDestroy:
		return "destroyed"
	default:
		return "unknown"
	}
}

func (p *diffPrinter) diffTypeString(id string, diffType internal.DiffType) string {
	id = fmt.Sprintf("# %s", id)
	desc := p.describeDiffType(diffType)
	if p.color {
		id = internal.BoldString(id)
		if diffType == internal.DiffTypeDestroy {
			desc = internal.RedString(desc)
		}
	}
	return fmt.Sprintf("%s will be %s", id, desc)
}

func (p *diffPrinter) diffTypeSummary(add, change, destroy int) string {
	head := "Summary:"
	if p.color {
		head = internal.BoldString(head)
	}
	return fmt.Sprintf("%s %d to %s, %d to %s, %d to %s.",
		head,
		add, internal.DiffTypeAdd,
		change, internal.DiffTypeChange,
		destroy, internal.DiffTypeDestroy,
	)
}

// collectDiffs iterates over all pairs, calls ObjectDiff on each, and returns
// only the pairs that have a non-empty diff. Missing pairs are logged and skipped.
func (p *diffPrinter) collectDiffs(ctx context.Context) ([]*internal.ObjectDiff, error) {
	var result []*internal.ObjectDiff
	for _, x := range p.pairs {
		slog.Debug("process pair", slog.String("id", x.ID))
		if x.IsMissing() {
			slog.Error("missing object", slog.String("id", x.ID))
			continue
		}
		d, err := p.objectDiffer.ObjectDiff(ctx, x)
		if err != nil {
			return nil, err
		}
		if d.Diff == "" {
			slog.Debug("no diff", slog.String("id", x.ID))
			continue
		}
		result = append(result, d)
	}
	return result, nil
}

// DiffStats holds counts of each diff type.
type DiffStats struct {
	Add, Change, Destroy int
}

// TemplateData is the root data passed to custom templates in template mode.
type TemplateData struct {
	Left    string
	Right   string
	HasDiff bool
	Stats   DiffStats
	Diffs   []*TemplateDiffItem
}

// TemplateDiffItem represents a diff of an object for templates.
type TemplateDiffItem struct {
	ID       string
	Diff     string
	DiffType string
	Left     *internal.Object
	Right    *internal.Object
}

// countDiffStats aggregates add/change/destroy counts from a slice of ObjectDiffs.
func countDiffStats(diffs []*internal.ObjectDiff) DiffStats {
	var s DiffStats
	for _, d := range diffs {
		switch d.Type {
		case internal.DiffTypeAdd:
			s.Add++
		case internal.DiffTypeChange:
			s.Change++
		case internal.DiffTypeDestroy:
			s.Destroy++
		}
	}
	return s
}

func (p *diffPrinter) printObjectIDList() error {
	xs := make([]string, len(p.pairs))
	for i, x := range p.pairs {
		xs[i] = x.ID
	}
	if _, err := fmt.Fprintln(p.out, strings.Join(xs, "\n")); err != nil {
		return err
	}
	return nil
}

func (p *diffPrinter) printObjectIDDiff(ctx context.Context) error {
	var (
		leftIDList  []string
		rightIDList []string
	)
	for _, x := range p.pairs {
		if x.Left != nil {
			leftIDList = append(leftIDList, x.ID)
		}
		if x.Right != nil {
			rightIDList = append(rightIDList, x.ID)
		}
	}
	var (
		join = func(xs []string) string {
			v := strings.Join(xs, "\n")
			if v != "" {
				return v + "\n"
			}
			return ""
		}
		left      = join(leftIDList)
		right     = join(rightIDList)
		newHeader = func(s string) string {
			if p.color {
				return internal.YellowString(s)
			}
			return s
		}
	)
	d, err := p.differ.Diff(ctx, &internal.DiffRequest{
		Left:       left,
		Right:      right,
		LeftLabel:  newHeader(p.left),
		RightLabel: newHeader(p.right),
		Color:      p.color,
		Context:    p.diffContext,
	})
	if err != nil {
		return err
	}
	if d.Diff == "" {
		slog.Debug("no diff")
		return nil
	}
	if _, err := fmt.Fprint(p.out, d.Diff); err != nil {
		return err
	}
	return ErrDiffFound
}

func (p *diffPrinter) printTextDiff(ctx context.Context) error {
	diffs, err := p.collectDiffs(ctx)
	if err != nil {
		return err
	}
	stats := countDiffStats(diffs)
	for _, d := range diffs {
		if p.verbose {
			if _, err := fmt.Fprintln(p.out, p.diffTypeString(d.Pair.ID, d.Type)); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprint(p.out, d.Diff); err != nil {
			return err
		}
	}
	if p.verbose {
		if _, err := fmt.Fprintf(p.out, "\n%s\n", p.diffTypeSummary(stats.Add, stats.Change, stats.Destroy)); err != nil {
			return err
		}
	}
	if len(diffs) == 0 {
		return nil
	}
	return ErrDiffFound
}

func (p *diffPrinter) printYamlDiff(ctx context.Context) error {
	diffs, err := p.collectDiffs(ctx)
	if err != nil {
		return err
	}
	if len(diffs) == 0 {
		return nil
	}

	result := make([]any, 0, len(diffs))
	for _, d := range diffs {
		y := map[string]any{
			"id":   d.Pair.ID,
			"diff": d.Diff,
			"type": d.Type.String(),
		}
		if a := d.Pair.Left; a != nil {
			y["left"] = a.Body
		}
		if a := d.Pair.Right; a != nil {
			y["right"] = a.Body
		}
		result = append(result, y)
	}

	b, err := p.marshaler.Marshal(ctx, result)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprint(p.out, string(b)); err != nil {
		return err
	}
	return ErrDiffFound
}

const defaultMarkdownTitleTemplate = "Objdiff Summary: {{ .LEFT_FILE }} <-> {{ .RIGHT_FILE }}"

func (p *diffPrinter) renderMarkdownTitle() (string, error) {
	tmplStr := p.markdownTitle
	if tmplStr == "" {
		tmplStr = defaultMarkdownTitleTemplate
	}
	tmpl, err := template.New("markdownTitle").Parse(tmplStr)
	if err != nil {
		return "", fmt.Errorf("failed to parse markdown title template: %w", err)
	}
	var buf strings.Builder
	data := struct {
		LEFT_FILE  string
		RIGHT_FILE string
	}{
		LEFT_FILE:  p.left,
		RIGHT_FILE: p.right,
	}
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("failed to execute markdown title template: %w", err)
	}
	return sanitizeMarkdownTitle(buf.String()), nil
}

func sanitizeMarkdownTitle(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

const (
	maxTemplateFileBytes   = 1 * 1024 * 1024 // 1MB
	maxTemplateRepeatBytes = 1 * 1024 * 1024 // 1MB
	maxTemplateUntilCount  = 100000
)

func safeSprigFuncMap() template.FuncMap {
	funcs := sprig.HermeticTxtFuncMap()
	delete(funcs, "env")
	delete(funcs, "expandenv")
	funcs["repeat"] = func(count int, str string) (string, error) {
		if count <= 0 || str == "" {
			return "", nil
		}
		if len(str) > maxTemplateRepeatBytes/count {
			return "", fmt.Errorf("repeat output exceeds maximum allowed size of %d bytes", maxTemplateRepeatBytes)
		}
		return strings.Repeat(str, count), nil
	}
	funcs["until"] = func(count int) ([]int, error) {
		if count > maxTemplateUntilCount || count < -maxTemplateUntilCount {
			return nil, fmt.Errorf("until count %d exceeds maximum allowed count of %d", count, maxTemplateUntilCount)
		}
		step := 1
		if count < 0 {
			step = -1
		}
		var res []int
		for i := 0; i != count; i += step {
			res = append(res, i)
		}
		return res, nil
	}
	return funcs
}

func resolveTemplate(input string, allowFile bool) (string, error) {
	if strings.HasPrefix(input, "@@") {
		return input[1:], nil
	}
	if strings.HasPrefix(input, "@") {
		if !allowFile {
			return "", errors.New("template file reference (@...) is not allowed")
		}
		filePath := input[1:]
		if filePath == "" {
			return "", errors.New("empty template file path")
		}
		filePath = filepath.Clean(filePath)
		f, err := os.Open(filePath)
		if err != nil {
			return "", fmt.Errorf("failed to read template file %q: %w", filePath, err)
		}
		defer func() {
			_ = f.Close()
		}()
		b, err := io.ReadAll(io.LimitReader(f, maxTemplateFileBytes+1))
		if err != nil {
			return "", fmt.Errorf("failed to read template file %q: %w", filePath, err)
		}
		if len(b) > maxTemplateFileBytes {
			return "", fmt.Errorf("template file %q exceeds maximum allowed size of %d bytes", filePath, maxTemplateFileBytes)
		}
		return string(b), nil
	}
	return input, nil
}

func (p *diffPrinter) printTemplateDiff(ctx context.Context) error {
	tmplContent, err := resolveTemplate(p.template, p.allowTemplateFile)
	if err != nil {
		return err
	}

	tmpl, err := template.New("template").Funcs(safeSprigFuncMap()).Parse(tmplContent)
	if err != nil {
		return fmt.Errorf("failed to parse template: %w", err)
	}

	diffs, err := p.collectDiffs(ctx)
	if err != nil {
		return err
	}

	stats := countDiffStats(diffs)
	items := make([]*TemplateDiffItem, 0, len(diffs))
	for _, d := range diffs {
		items = append(items, &TemplateDiffItem{
			ID:       d.Pair.ID,
			Diff:     d.Diff,
			DiffType: d.Type.String(),
			Left:     d.Pair.Left,
			Right:    d.Pair.Right,
		})
	}

	data := TemplateData{
		Left:    p.left,
		Right:   p.right,
		HasDiff: len(diffs) > 0,
		Stats:   stats,
		Diffs:   items,
	}

	if err := tmpl.Execute(p.out, data); err != nil {
		return fmt.Errorf("failed to execute template: %w", err)
	}

	if len(diffs) == 0 {
		return nil
	}
	return ErrDiffFound
}

const (
	markdownSummaryTmplSource = `{{ .Heading }} {{ .Title }}

| **{{ .AddLabel }}** | **{{ .ChangeLabel }}** | **{{ .DestroyLabel }}** |
| :---: | :---: | :---: |
| {{ .Add }} | {{ .Change }} | {{ .Destroy }} |
`
	markdownDiffTmplSource = `{{ range . }}
<details>
<summary><b>{{ .DiffType }}</b> <code>{{ .ID }}</code></summary>

{{ .Fence }} diff
{{ .Diff }}{{ .Fence }}

</details>
{{ end }}`
)

var (
	markdownTemplatesOnce sync.Once
	markdownSummaryTmpl   *template.Template
	markdownDiffTmpl      *template.Template
)

func getMarkdownTemplates() (*template.Template, *template.Template) {
	markdownTemplatesOnce.Do(func() {
		markdownSummaryTmpl = template.Must(template.New("summary").Parse(markdownSummaryTmplSource))
		markdownDiffTmpl = template.Must(template.New("diff").Parse(markdownDiffTmplSource))
	})
	return markdownSummaryTmpl, markdownDiffTmpl
}

func (p *diffPrinter) printMarkdownDiff(ctx context.Context) error {
	title, err := p.renderMarkdownTitle()
	if err != nil {
		return err
	}

	heading := strings.Repeat("#", int(p.markdownHeadingLevel))
	summaryNoDiff := fmt.Sprintf("%s %s\n\nNo changes.", heading, title)

	type summaryData struct {
		Heading      string
		Title        string
		AddLabel     string
		ChangeLabel  string
		DestroyLabel string
		Add          int
		Change       int
		Destroy      int
	}

	type Item struct {
		ID, Diff, DiffType, Fence string
	}

	diffs, err := p.collectDiffs(ctx)
	if err != nil {
		return err
	}
	if len(diffs) == 0 {
		if _, err := fmt.Fprintln(p.out, summaryNoDiff); err != nil {
			return err
		}
		return nil
	}

	stats := countDiffStats(diffs)
	items := make([]Item, 0, len(diffs))
	for _, d := range diffs {
		diffStr := d.Diff
		if diffStr != "" && !strings.HasSuffix(diffStr, "\n") {
			diffStr += "\n"
		}
		items = append(items, Item{
			ID:       escapeMarkdownHTML(d.Pair.ID),
			Diff:     diffStr,
			DiffType: escapeMarkdownHTML(d.Type.String()),
			Fence:    markdownCodeFence(diffStr),
		})
	}

	summaryTemplate, diffTemplate := getMarkdownTemplates()
	if err := summaryTemplate.Execute(p.out, summaryData{
		Heading:      heading,
		Title:        title,
		AddLabel:     internal.DiffTypeAdd.String(),
		ChangeLabel:  internal.DiffTypeChange.String(),
		DestroyLabel: internal.DiffTypeDestroy.String(),
		Add:          stats.Add,
		Change:       stats.Change,
		Destroy:      stats.Destroy,
	}); err != nil {
		return fmt.Errorf("failed to execute markdown summary template: %w", err)
	}

	if err := diffTemplate.Execute(p.out, items); err != nil {
		return fmt.Errorf("failed to execute markdown diff template: %w", err)
	}
	return ErrDiffFound
}

func markdownCodeFence(content string) string {
	maxRun := 0
	curr := 0
	for _, r := range content {
		if r == '`' {
			curr++
			if curr > maxRun {
				maxRun = curr
			}
		} else {
			curr = 0
		}
	}
	fenceLen := max(3, maxRun+1)
	return strings.Repeat("`", fenceLen)
}

// escapeMarkdownHTML sanitizes strings placed inside HTML elements like <summary> and <code>.
// It escapes '&' and '<' to prevent HTML element injection while preserving the literal '>'
// character used as the default Kubernetes Object ID separator.
func escapeMarkdownHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	return s
}
