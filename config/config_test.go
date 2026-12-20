package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/berquerant/k8s-object-diff-go/internal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigOutMode(t *testing.T) {
	for _, tc := range []struct {
		title string
		out   string
		want  OutMode
	}{
		{title: "text", out: "text", want: OutModeText},
		{title: "yaml", out: "yaml", want: OutModeYaml},
		{title: "id", out: "id", want: OutModeID},
		{title: "idlist", out: "idlist", want: OutModeIDList},
		{title: "markdown", out: "markdown", want: OutModeMarkdown},
		{title: "template", out: "template", want: OutModeTemplate},
		{title: "unknown", out: "unknown", want: OutModeUnknown},
		{title: "empty", out: "", want: OutModeUnknown},
	} {
		t.Run(tc.title, func(t *testing.T) {
			c := &Config{Out: tc.out}
			assert.Equal(t, tc.want, c.OutMode())
		})
	}
}

func TestConfigDiffCommand(t *testing.T) {
	diffPath, err := exec.LookPath("diff")
	require.NoError(t, err, "system 'diff' binary should exist for testing")

	for _, tc := range []struct {
		title       string
		diffCommand string
		wantCmd     []string
		wantErr     error
		wantErrIs   bool
	}{
		{
			title:       "empty command",
			diffCommand: "",
			wantErr:     ErrNoDiffCommand,
			wantErrIs:   true,
		},
		{
			title:       "whitespace only",
			diffCommand: "   ",
			wantErr:     ErrNoDiffCommand,
			wantErrIs:   true,
		},
		{
			title:       "single command without args",
			diffCommand: "diff",
			wantCmd:     []string{diffPath},
		},
		{
			title:       "command with multiple arguments",
			diffCommand: "diff -u --ignore-all-space",
			wantCmd:     []string{diffPath, "-u", "--ignore-all-space"},
		},
		{
			title:       "command with extra whitespace",
			diffCommand: "  diff   -u   -w  ",
			wantCmd:     []string{diffPath, "-u", "-w"},
		},
		{
			title:       "nonexistent command",
			diffCommand: "nonexistent-diff-binary-xyz123",
			wantErr:     exec.ErrNotFound,
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			c := &Config{DiffCommand: tc.diffCommand}
			got, err := c.diffCommand()
			if tc.wantErr != nil {
				if tc.wantErrIs {
					assert.ErrorIs(t, err, tc.wantErr)
				} else {
					assert.Error(t, err)
				}
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantCmd, got)
		})
	}
}

func TestConfigNewDiffer(t *testing.T) {
	for _, tc := range []struct {
		title       string
		diffCommand string
		wantType    string
		wantErr     bool
	}{
		{
			title:       "default differs with DMPDiffer",
			diffCommand: "",
			wantType:    "*internal.DMPDiffer",
		},
		{
			title:       "custom diffCommand uses ProcessDiffer",
			diffCommand: "diff -u",
			wantType:    "*internal.ProcessDiffer",
		},
		{
			title:       "invalid command returns error",
			diffCommand: "nonexistent-diff-binary-xyz123",
			wantErr:     true,
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			c := &Config{DiffCommand: tc.diffCommand}
			d, err := c.newDiffer()
			if tc.wantErr {
				assert.Error(t, err)
				assert.Nil(t, d)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, d)
			assert.Equal(t, tc.wantType, fmt.Sprintf("%T", d))
		})
	}
}

func TestConfigClone(t *testing.T) {
	for _, tc := range []struct {
		title string
		cfg   *Config
	}{
		{
			title: "nil config",
			cfg:   nil,
		},
		{
			title: "empty config",
			cfg:   &Config{},
		},
		{
			title: "populated config with slices",
			cfg: &Config{
				Context:             5,
				Separator:           "/",
				Indent:              4,
				Out:                 "yaml",
				Color:               true,
				Labels:              []string{"lbl1", "lbl2"},
				IgnoreMatchingLines: []string{"^#", "test"},
				IgnoreFields:        []string{"spec.replicas"},
				IgnoreLabels:        []string{"app"},
				IgnoreAnnotations:   []string{"build"},
			},
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			got := tc.cfg.Clone()
			if tc.cfg == nil {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, tc.cfg, got)

			// Verify mutating clone slice contents does not affect original
			if len(tc.cfg.Labels) > 0 {
				got.Labels[0] = "mutated"
				assert.NotEqual(t, tc.cfg.Labels[0], got.Labels[0])
			}
			if len(tc.cfg.IgnoreMatchingLines) > 0 {
				got.IgnoreMatchingLines = append(got.IgnoreMatchingLines, "extra")
				assert.NotContains(t, tc.cfg.IgnoreMatchingLines, "extra")
			}
			if len(tc.cfg.IgnoreFields) > 0 {
				got.IgnoreFields = append(got.IgnoreFields, "extra")
				assert.NotContains(t, tc.cfg.IgnoreFields, "extra")
			}
			if len(tc.cfg.IgnoreLabels) > 0 {
				got.IgnoreLabels = append(got.IgnoreLabels, "extra")
				assert.NotContains(t, tc.cfg.IgnoreLabels, "extra")
			}
			if len(tc.cfg.IgnoreAnnotations) > 0 {
				got.IgnoreAnnotations = append(got.IgnoreAnnotations, "extra")
				assert.NotContains(t, tc.cfg.IgnoreAnnotations, "extra")
			}
		})
	}
}

func TestMarkdownCodeFence(t *testing.T) {
	for _, tc := range []struct {
		title   string
		content string
		want    string
	}{
		{
			title:   "no backticks",
			content: "hello world\n+ foo: bar\n",
			want:    "```",
		},
		{
			title:   "single backtick",
			content: "`inline code`",
			want:    "```",
		},
		{
			title:   "double backticks",
			content: "``code``",
			want:    "```",
		},
		{
			title:   "triple backticks",
			content: "```bash\necho 1\n```",
			want:    "````",
		},
		{
			title:   "quad backticks",
			content: "````markdown\n```\n````",
			want:    "`````",
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			assert.Equal(t, tc.want, markdownCodeFence(tc.content))
		})
	}
}

func TestDiffPrinterModes(t *testing.T) {
	pairs := []*internal.ObjectPair{
		{
			ID: "v1>Pod>default>nginx",
			Left: &internal.Object{
				Header: internal.ObjectHeader{
					APIVersion: "v1",
					Kind:       "Pod",
					Metadata: internal.ObjectMeta{
						Name:      "nginx",
						Namespace: "default",
					},
				},
				Body: "apiVersion: v1\nkind: Pod\n",
			},
			Right: &internal.Object{
				Header: internal.ObjectHeader{
					APIVersion: "v1",
					Kind:       "Pod",
					Metadata: internal.ObjectMeta{
						Name:      "nginx",
						Namespace: "default",
					},
				},
				Body: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: nginx\n",
			},
		},
	}

	for _, tc := range []struct {
		title        string
		mode         OutMode
		wantContains []string
		wantErr      error
	}{
		{
			title:        "idlist mode",
			mode:         OutModeIDList,
			wantContains: []string{"v1>Pod>default>nginx"},
			wantErr:      nil,
		},
		{
			title:        "id mode",
			mode:         OutModeID,
			wantContains: []string{},
			wantErr:      nil,
		},
		{
			title:        "yaml mode",
			mode:         OutModeYaml,
			wantContains: []string{"id: v1>Pod>default>nginx", "type: change"},
			wantErr:      ErrDiffFound,
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			var buf bytes.Buffer
			differ := internal.NewDMPDiffer()
			p := &diffPrinter{
				mode:         tc.mode,
				pairs:        pairs,
				differ:       differ,
				objectDiffer: internal.NewObjectDiffBuilder(differ, "left", "right", 3, false),
				marshaler:    internal.NewYamlMarshaler(2, false),
				left:         "left",
				right:        "right",
				out:          &buf,
			}
			err := p.print(context.Background())
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
			} else {
				assert.NoError(t, err)
			}
			for _, s := range tc.wantContains {
				assert.Contains(t, buf.String(), s)
			}
		})
	}
}

func TestConfigValidate(t *testing.T) {
	for _, tc := range []struct {
		title   string
		cfg     Config
		wantErr string
	}{
		{
			title: "zero value config is valid",
			cfg:   Config{},
		},
		{
			title: "valid full config",
			cfg: Config{
				Context:              3,
				Out:                  string(OutModeMarkdown),
				Indent:               2,
				MarkdownHeadingLevel: 6,
			},
		},
		{
			title: "valid template config",
			cfg: Config{
				Out:      string(OutModeTemplate),
				Template: "{{ .Left }}",
			},
		},
		{
			title:   "negative context",
			cfg:     Config{Context: -1},
			wantErr: "invalid context length",
		},
		{
			title:   "unknown out mode",
			cfg:     Config{Out: "invalid"},
			wantErr: "invalid out",
		},
		{
			title:   "negative indent",
			cfg:     Config{Indent: -1},
			wantErr: "invalid indent",
		},
		{
			title:   "indent exceeds max",
			cfg:     Config{Indent: MaxIndent + 1},
			wantErr: "invalid indent",
		},
		{
			title:   "markdown heading exceeds max",
			cfg:     Config{MarkdownHeadingLevel: MaxMarkdownHeadingLevel + 1},
			wantErr: "invalid markdown heading level",
		},
		{
			title:   "template mode without template",
			cfg:     Config{Out: string(OutModeTemplate)},
			wantErr: "--template is required",
		},
		{
			title:   "non-template mode with template",
			cfg:     Config{Out: string(OutModeText), Template: "{{ .Left }}"},
			wantErr: "--template is only allowed",
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			}
		})
	}
}

type failingWriter struct {
	err error
}

func (w failingWriter) Write(_ []byte) (int, error) {
	return 0, w.err
}

func TestDiffPrinterWriteError(t *testing.T) {
	writeErr := errors.New("write failed")
	pair := &internal.ObjectPair{
		ID: "v1>Pod>default>nginx",
		Left: &internal.Object{
			Header: internal.ObjectHeader{
				APIVersion: "v1",
				Kind:       "Pod",
				Metadata:   internal.ObjectMeta{Namespace: "default", Name: "nginx"},
			},
			Body: "apiVersion: v1\nkind: Pod\n",
		},
	}
	differ := internal.NewDMPDiffer()
	for _, mode := range []OutMode{OutModeIDList, OutModeID, OutModeText, OutModeYaml, OutModeMarkdown} {
		t.Run(string(mode), func(t *testing.T) {
			p := &diffPrinter{
				mode:                 mode,
				pairs:                []*internal.ObjectPair{pair},
				differ:               differ,
				objectDiffer:         internal.NewObjectDiffBuilder(differ, "left", "right", 3, false),
				marshaler:            internal.NewYamlMarshaler(2, false),
				left:                 "left",
				right:                "right",
				markdownHeadingLevel: 1,
				out:                  failingWriter{err: writeErr},
			}
			err := p.print(context.Background())
			assert.ErrorIs(t, err, writeErr)
		})
	}
}

type staticDiffer struct {
	diff string
}

func (d staticDiffer) Diff(_ context.Context, _ *internal.DiffRequest) (*internal.DiffResponse, error) {
	return &internal.DiffResponse{Diff: d.diff}, nil
}

func TestMarkdownSecurityHardening(t *testing.T) {
	t.Run("closing fence starts on a new line when diff lacks trailing newline", func(t *testing.T) {
		var buf bytes.Buffer
		differ := staticDiffer{diff: "--- left\n+++ right\n-a\n+b"} // no trailing newline
		pair := &internal.ObjectPair{
			ID: "v1>ConfigMap>default>cm",
			Left: &internal.Object{
				Body: "a",
			},
			Right: &internal.Object{
				Body: "b",
			},
		}
		p := &diffPrinter{
			mode:                 OutModeMarkdown,
			pairs:                []*internal.ObjectPair{pair},
			differ:               differ,
			objectDiffer:         internal.NewObjectDiffBuilder(differ, "left", "right", 3, false),
			left:                 "left",
			right:                "right",
			markdownHeadingLevel: 1,
			out:                  &buf,
		}
		err := p.print(context.Background())
		assert.ErrorIs(t, err, ErrDiffFound)
		assert.Contains(t, buf.String(), "+b\n```\n")
	})

	t.Run("sanitizes newlines in markdown title", func(t *testing.T) {
		p := &diffPrinter{
			left:          "left\n## injected",
			right:         "right\r\n<script>",
			markdownTitle: "Title: {{ .LEFT_FILE }} <-> {{ .RIGHT_FILE }}",
		}
		got, err := p.renderMarkdownTitle()
		require.NoError(t, err)
		assert.NotContains(t, got, "\n")
		assert.NotContains(t, got, "\r")
		assert.Equal(t, "Title: left ## injected <-> right <script>", got)
	})
}

func TestResolveTemplateSizeLimit(t *testing.T) {
	dir := t.TempDir()
	oversized := filepath.Join(dir, "huge.tmpl")
	require.NoError(t, os.WriteFile(oversized, bytes.Repeat([]byte("a"), maxTemplateFileBytes+1), 0o600))

	_, err := resolveTemplate("@"+oversized, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds maximum allowed size")
}

func TestLimitedBuffer(t *testing.T) {
	b := &limitedBuffer{limit: 5}
	n, err := b.Write([]byte("hello"))
	require.NoError(t, err)
	assert.Equal(t, 5, n)

	_, err = b.Write([]byte("!"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds maximum allowed size")
	assert.Equal(t, "hello", b.String())
}

func TestSafeSprigFuncMapBounds(t *testing.T) {
	funcs := safeSprigFuncMap()

	t.Run("disabled functions", func(t *testing.T) {
		for _, name := range []string{"env", "expandenv", "randInt"} {
			t.Run(name, func(t *testing.T) {
				assert.NotContains(t, funcs, name)
			})
		}
	})

	t.Run("repeat", func(t *testing.T) {
		repeatFn, ok := funcs["repeat"].(func(int, string) (string, error))
		require.True(t, ok)

		for _, tc := range []struct {
			name        string
			count       int
			str         string
			want        string
			errContains string
		}{
			{name: "basic repeat", count: 3, str: "ab", want: "ababab"},
			{name: "zero count", count: 0, str: "ab", want: ""},
			{name: "negative count", count: -1, str: "ab", want: ""},
			{name: "empty string", count: 5, str: "", want: ""},
			{name: "exceeds limit", count: maxTemplateRepeatBytes + 1, str: "a", errContains: "exceeds maximum allowed size"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := repeatFn(tc.count, tc.str)
				if tc.errContains != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tc.errContains)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	})

	t.Run("until", func(t *testing.T) {
		untilFn, ok := funcs["until"].(func(int) ([]int, error))
		require.True(t, ok)

		for _, tc := range []struct {
			name        string
			count       int
			want        []int
			errContains string
		}{
			{name: "positive", count: 3, want: []int{0, 1, 2}},
			{name: "negative", count: -3, want: []int{0, -1, -2}},
			{name: "zero", count: 0, want: nil},
			{name: "exceeds positive limit", count: maxTemplateUntilCount + 1, errContains: "exceeds maximum allowed count"},
			{name: "exceeds negative limit", count: -(maxTemplateUntilCount + 1), errContains: "exceeds maximum allowed count"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := untilFn(tc.count)
				if tc.errContains != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tc.errContains)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	})

	t.Run("untilStep", func(t *testing.T) {
		untilStepFn, ok := funcs["untilStep"].(func(int, int, int) ([]int, error))
		require.True(t, ok)

		for _, tc := range []struct {
			name        string
			start       int
			stop        int
			step        int
			want        []int
			errContains string
		}{
			{name: "ascending", start: 0, stop: 5, step: 2, want: []int{0, 2, 4}},
			{name: "descending", start: 5, stop: 0, step: -2, want: []int{5, 3, 1}},
			{name: "equal bounds", start: 3, stop: 3, step: 1, want: []int{}},
			{name: "zero step", start: 0, stop: 5, step: 0, want: []int{}},
			{name: "wrong direction ascending", start: 0, stop: 5, step: -1, want: []int{}},
			{name: "wrong direction descending", start: 5, stop: 0, step: 1, want: []int{}},
			{name: "exceeds ascending limit", start: 0, stop: maxTemplateUntilCount + 1, step: 1, errContains: "exceeds maximum allowed count"},
			{name: "exceeds descending limit", start: maxTemplateUntilCount + 1, stop: 0, step: -1, errContains: "exceeds maximum allowed count"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := untilStepFn(tc.start, tc.stop, tc.step)
				if tc.errContains != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tc.errContains)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	})

	t.Run("seq", func(t *testing.T) {
		seqFn, ok := funcs["seq"].(func(...int) (string, error))
		require.True(t, ok)

		for _, tc := range []struct {
			name        string
			params      []int
			want        string
			errContains string
		}{
			{name: "no args", params: nil, want: ""},
			{name: "one arg ascending", params: []int{5}, want: "1 2 3 4 5"},
			{name: "one arg equal", params: []int{1}, want: "1"},
			{name: "one arg descending", params: []int{-1}, want: "1 0 -1"},
			{name: "two args ascending", params: []int{2, 5}, want: "2 3 4 5"},
			{name: "two args descending", params: []int{5, 2}, want: "5 4 3 2"},
			{name: "three args ascending", params: []int{1, 2, 5}, want: "1 3 5"},
			{name: "three args descending", params: []int{5, -2, 1}, want: "5 3 1"},
			{name: "three args zero step", params: []int{1, 0, 5}, want: ""},
			{name: "three args wrong direction", params: []int{1, -2, 5}, want: ""},
			{name: "too many args", params: []int{1, 2, 3, 4}, want: ""},
			{name: "exceeds limit", params: []int{maxTemplateUntilCount + 1}, errContains: "exceeds maximum allowed count"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := seqFn(tc.params...)
				if tc.errContains != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tc.errContains)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	})

	t.Run("indent", func(t *testing.T) {
		indentFn, ok := funcs["indent"].(func(int, string) (string, error))
		require.True(t, ok)

		for _, tc := range []struct {
			name        string
			spaces      int
			v           string
			want        string
			errContains string
		}{
			{name: "multiline", spaces: 2, v: "a\nb", want: "  a\n  b"},
			{name: "zero spaces", spaces: 0, v: "a\nb", want: "a\nb"},
			{name: "negative spaces", spaces: -1, v: "a", errContains: "must be >= 0"},
			{name: "exceeds limit", spaces: maxTemplateRepeatBytes + 1, v: "a", errContains: "exceeds maximum allowed size"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := indentFn(tc.spaces, tc.v)
				if tc.errContains != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tc.errContains)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	})

	t.Run("nindent", func(t *testing.T) {
		nindentFn, ok := funcs["nindent"].(func(int, string) (string, error))
		require.True(t, ok)

		for _, tc := range []struct {
			name        string
			spaces      int
			v           string
			want        string
			errContains string
		}{
			{name: "multiline", spaces: 2, v: "a\nb", want: "\n  a\n  b"},
			{name: "zero spaces", spaces: 0, v: "a\nb", want: "\na\nb"},
			{name: "negative spaces", spaces: -1, v: "a", errContains: "must be >= 0"},
			{name: "exceeds limit", spaces: maxTemplateRepeatBytes + 1, v: "a", errContains: "exceeds maximum allowed size"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := nindentFn(tc.spaces, tc.v)
				if tc.errContains != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tc.errContains)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	})
}

func TestRunWithReadersCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := &Config{
		Out:       string(OutModeText),
		Separator: ">",
		Indent:    2,
		Context:   3,
	}
	var buf bytes.Buffer
	err := c.runWithReaders(ctx, &buf, strings.NewReader("apiVersion: v1\nkind: Pod\nmetadata:\n  name: a\n"), strings.NewReader(""))
	assert.ErrorIs(t, err, context.Canceled)
}

