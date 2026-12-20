package config

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	sprig "github.com/Masterminds/sprig/v3"
	"github.com/berquerant/k8s-object-diff-go/internal"
)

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

const (
	maxTemplateFileBytes   = 1 * 1024 * 1024 // 1MB
	maxTemplateRepeatBytes = 1 * 1024 * 1024 // 1MB
	maxTemplateUntilCount  = 100000
)

// safeSprigFuncMap returns a hermetic Sprig function map safe for untrusted templates.
// It removes environment and non-deterministic functions (env, expandenv, randInt) and
// wraps amplification-prone functions (repeat, indent, nindent, until, untilStep, seq)
// with bounded memory/count limits.
func safeSprigFuncMap() template.FuncMap {
	funcs := sprig.HermeticTxtFuncMap()
	delete(funcs, "env")
	delete(funcs, "expandenv")
	delete(funcs, "randInt")
	funcs["repeat"] = boundedRepeat
	funcs["until"] = boundedUntil
	funcs["untilStep"] = boundedUntilStep
	funcs["seq"] = boundedSeq
	funcs["indent"] = boundedIndent
	funcs["nindent"] = boundedNindent
	return funcs
}

// boundedRepeat repeats str count times, returning an empty string when count <= 0 or
// str is empty, and returning an error if the resulting byte length exceeds maxTemplateRepeatBytes.
func boundedRepeat(count int, str string) (string, error) {
	if count <= 0 || str == "" {
		return "", nil
	}
	if len(str) > maxTemplateRepeatBytes/count {
		return "", fmt.Errorf("repeat output exceeds maximum allowed size of %d bytes", maxTemplateRepeatBytes)
	}
	return strings.Repeat(str, count), nil
}

// boundedUntil returns a slice of integers from 0 toward count (exclusive), stepping by +1
// for positive count or -1 for negative count. Returns an error if |count| exceeds maxTemplateUntilCount.
func boundedUntil(count int) ([]int, error) {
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

// boundedUntilStep returns a slice of integers from start toward stop (exclusive) in increments of step.
// It returns an empty slice when start == stop, step == 0, or step points away from stop,
// guards against signed int overflow, and returns an error if the element count exceeds maxTemplateUntilCount.
func boundedUntilStep(start, stop, step int) ([]int, error) {
	if start == stop || step == 0 {
		return []int{}, nil
	}
	if (stop > start && step < 0) || (stop < start && step > 0) {
		return []int{}, nil
	}
	var res []int
	if stop > start {
		for i := start; i < stop; i += step {
			if len(res) >= maxTemplateUntilCount {
				return nil, fmt.Errorf("untilStep count exceeds maximum allowed count of %d", maxTemplateUntilCount)
			}
			res = append(res, i)
			if i > math.MaxInt-step {
				break
			}
		}
		return res, nil
	}
	for i := start; i > stop; i += step {
		if len(res) >= maxTemplateUntilCount {
			return nil, fmt.Errorf("untilStep count exceeds maximum allowed count of %d", maxTemplateUntilCount)
		}
		res = append(res, i)
		if i < math.MinInt-step {
			break
		}
	}
	return res, nil
}

// boundedSeq formats an inclusive integer sequence as a space-separated string, matching Sprig's seq:
//   - 1 arg (end): 1..end (step +1 or -1)
//   - 2 args (start, end): start..end (step +1 or -1)
//   - 3 args (start, step, end): start..end by step
//
// It returns an empty string for 0 args, >3 args, step == 0, or a step pointing away from end,
// guards against signed int overflow, and returns an error if the element count exceeds maxTemplateUntilCount.
func boundedSeq(params ...int) (string, error) {
	var start, end, step int
	switch len(params) {
	case 1:
		start, end, step = 1, params[0], 1
		if end < start {
			step = -1
		}
	case 2:
		start, end, step = params[0], params[1], 1
		if end < start {
			step = -1
		}
	case 3:
		start, step, end = params[0], params[1], params[2]
		if step == 0 {
			return "", nil
		}
		if (end > start && step < 0) || (end < start && step > 0) {
			return "", nil
		}
	default:
		return "", nil
	}
	if start == end {
		return strconv.Itoa(start), nil
	}
	var b strings.Builder
	count := 0
	if end > start {
		for i := start; i <= end; i += step {
			if count >= maxTemplateUntilCount {
				return "", fmt.Errorf("seq count exceeds maximum allowed count of %d", maxTemplateUntilCount)
			}
			if count > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(strconv.Itoa(i))
			count++
			if i > math.MaxInt-step {
				break
			}
		}
		return b.String(), nil
	}
	for i := start; i >= end; i += step {
		if count >= maxTemplateUntilCount {
			return "", fmt.Errorf("seq count exceeds maximum allowed count of %d", maxTemplateUntilCount)
		}
		if count > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(strconv.Itoa(i))
		count++
		if i < math.MinInt-step {
			break
		}
	}
	return b.String(), nil
}

// boundedIndent prefixes every line in v with spaces ASCII space characters.
// Returns an error if spaces < 0 or if the resulting byte length exceeds maxTemplateRepeatBytes.
func boundedIndent(spaces int, v string) (string, error) {
	if spaces < 0 {
		return "", fmt.Errorf("indent spaces %d must be >= 0", spaces)
	}
	if spaces == 0 {
		return v, nil
	}
	lines := strings.Count(v, "\n") + 1
	if spaces > maxTemplateRepeatBytes/lines || len(v) > maxTemplateRepeatBytes-spaces*lines {
		return "", fmt.Errorf("indent output exceeds maximum allowed size of %d bytes", maxTemplateRepeatBytes)
	}
	pad := strings.Repeat(" ", spaces)
	return pad + strings.ReplaceAll(v, "\n", "\n"+pad), nil
}

// boundedNindent behaves like boundedIndent and prepends a leading newline.
// Returns an error if spaces < 0 or if the resulting byte length exceeds maxTemplateRepeatBytes.
func boundedNindent(spaces int, v string) (string, error) {
	if spaces < 0 {
		return "", fmt.Errorf("nindent spaces %d must be >= 0", spaces)
	}
	if spaces == 0 {
		return "\n" + v, nil
	}
	lines := strings.Count(v, "\n") + 1
	if spaces > maxTemplateRepeatBytes/lines || len(v)+1 > maxTemplateRepeatBytes-spaces*lines {
		return "", fmt.Errorf("nindent output exceeds maximum allowed size of %d bytes", maxTemplateRepeatBytes)
	}
	pad := strings.Repeat(" ", spaces)
	return "\n" + pad + strings.ReplaceAll(v, "\n", "\n"+pad), nil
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
