package config_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/berquerant/k8s-object-diff-go/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	chartRepoName       = "external-secrets"
	chartRepoURL        = "https://charts.external-secrets.io"
	chartTemplateName   = "external-secrets"
	chartName           = "external-secrets/external-secrets"
	leftChartVersion    = "0.10.7"
	rightChartVersion   = "0.18.2"
	externalDiffCommand = "diff"
	externalHelmCommand = "helm"
)

func renderChart(filename, version string) error {
	f, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer f.Close()

	cmdPath, err := exec.LookPath(externalHelmCommand)
	if err != nil {
		return err
	}

	if err := exec.Command(cmdPath, "repo", "add", chartRepoName, chartRepoURL).Run(); err != nil {
		return err
	}

	cmd := exec.Command(cmdPath, "template", chartTemplateName, chartName, "--version", version)
	cmd.Stdout = f
	if err := cmd.Run(); err != nil {
		return err
	}

	return nil
}

func BenchmarkRun(b *testing.B) {
	dir := b.TempDir()
	left := filepath.Join(dir, "eso-"+leftChartVersion+".yml")
	right := filepath.Join(dir, "eso-"+rightChartVersion+".yml")

	if _, err := exec.LookPath(externalDiffCommand); err != nil {
		b.Fatal(err)
	}
	if err := renderChart(left, leftChartVersion); err != nil {
		b.Fatal(err)
	}
	if err := renderChart(right, rightChartVersion); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	b.Run("builtin", func(b *testing.B) {
		b.ReportAllocs()
		c := &config.Config{
			Quiet:             true,
			AllowDuplicateKey: true,
			Out:               string(config.OutModeText),
		}
		for b.Loop() {
			_ = c.Run(io.Discard, left, right)
		}
	})
	b.Run("external", func(b *testing.B) {
		b.ReportAllocs()
		c := &config.Config{
			Quiet:             true,
			AllowDuplicateKey: true,
			Out:               string(config.OutModeText),
			DiffCommand:       externalDiffCommand,
		}
		for b.Loop() {
			_ = c.Run(io.Discard, left, right)
		}
	})
}

func TestStdinInput(t *testing.T) {
	const (
		manifest1 = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
data:
  os: debian`
		manifest2 = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
data:
  os: ubuntu`
	)
	file := filepath.Join(t.TempDir(), "test.yml")
	require.NoError(t, os.WriteFile(file, []byte(manifest1), 0o644))

	for _, tc := range []struct {
		name        string
		left, right string
		useStdin    bool
		wantErrIs   error
		errContains string
		wantDiff    string
	}{
		{
			name:        "2 stdins disallowed",
			left:        "-",
			right:       "-",
			errContains: "cannot be specified for both left and right",
		},
		{
			name:      "right stdin",
			left:      file,
			right:     "-",
			useStdin:  true,
			wantErrIs: config.ErrDiffFound,
			wantDiff: fmt.Sprintf(`--- %s v1>ConfigMap>>test
+++ - v1>ConfigMap>>test
@@ -1,6 +1,6 @@
 apiVersion: v1
 data:
-  os: debian
+  os: ubuntu
 kind: ConfigMap
 metadata:
   name: test
`, file),
		},
		{
			name:      "left stdin",
			left:      "-",
			right:     file,
			useStdin:  true,
			wantErrIs: config.ErrDiffFound,
			wantDiff: fmt.Sprintf(`--- - v1>ConfigMap>>test
+++ %s v1>ConfigMap>>test
@@ -1,6 +1,6 @@
 apiVersion: v1
 data:
-  os: ubuntu
+  os: debian
 kind: ConfigMap
 metadata:
   name: test
`, file),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var c config.Config
			c.Separator = ">"
			c.Indent = 2
			c.Context = 3
			if tc.useStdin {
				c.Stdin = bytes.NewBufferString(manifest2)
			}
			var got bytes.Buffer
			err := c.Run(&got, tc.left, tc.right)
			if tc.errContains != "" {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tc.errContains)
				return
			}
			if tc.wantErrIs != nil {
				assert.ErrorIs(t, err, tc.wantErrIs)
			} else {
				assert.NoError(t, err)
			}
			if tc.wantDiff != "" {
				assert.Equal(t, tc.wantDiff, got.String())
			}
		})
	}
}

func TestMarkdownTitle(t *testing.T) {
	const (
		manifest1 = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
data:
  os: debian`
		manifest2 = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
data:
  os: ubuntu`
	)

	dir := t.TempDir()
	leftFile := filepath.Join(dir, "left.yml")
	rightFile := filepath.Join(dir, "right.yml")
	require.NoError(t, os.WriteFile(leftFile, []byte(manifest1), 0o644))
	require.NoError(t, os.WriteFile(rightFile, []byte(manifest2), 0o644))

	for _, tc := range []struct {
		title         string
		markdownTitle string
		labels        []string
		wantTitle     string
		wantErrIs     error
		errContains   string
	}{
		{
			title:     "default title",
			wantTitle: fmt.Sprintf("# Objdiff Summary: %s <-> %s", leftFile, rightFile),
			wantErrIs: config.ErrDiffFound,
		},
		{
			title:         "custom title with template variables",
			markdownTitle: "Comparison of {{ .LEFT_FILE }} and {{ .RIGHT_FILE }}",
			wantTitle:     fmt.Sprintf("# Comparison of %s and %s", leftFile, rightFile),
			wantErrIs:     config.ErrDiffFound,
		},
		{
			title:         "custom title with labels",
			markdownTitle: "[{{ .LEFT_FILE }}] vs [{{ .RIGHT_FILE }}]",
			labels:        []string{"prod", "stg"},
			wantTitle:     "# [prod] vs [stg]",
			wantErrIs:     config.ErrDiffFound,
		},
		{
			title:         "invalid title template",
			markdownTitle: "{{ .INVALID",
			errContains:   "failed to parse markdown title template",
		},
		{
			title:     "label containing template syntax is not double-evaluated",
			labels:    []string{"{{ .Add }}", "{{ broken"},
			wantTitle: "# Objdiff Summary: {{ .Add }} <-> {{ broken",
			wantErrIs: config.ErrDiffFound,
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			var c config.Config
			c.Out = string(config.OutModeMarkdown)
			c.MarkdownTitle = tc.markdownTitle
			c.Labels = tc.labels
			var got bytes.Buffer
			err := c.Run(&got, leftFile, rightFile)
			if tc.errContains != "" {
				assert.Error(t, err)
				assert.Contains(t, err.Error(), tc.errContains)
				return
			}
			if tc.wantErrIs != nil {
				assert.ErrorIs(t, err, tc.wantErrIs)
			} else {
				assert.NoError(t, err)
			}
			if tc.wantTitle != "" {
				assert.Contains(t, got.String(), tc.wantTitle)
			}
		})
	}
}

func TestTemplateMode_OptionsValidation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dummy.yml")
	require.NoError(t, os.WriteFile(file, []byte(""), 0o644))

	for _, tc := range []struct {
		name        string
		out         config.OutMode
		template    string
		errContains string
	}{
		{
			name:        "template required for template mode",
			out:         config.OutModeTemplate,
			errContains: "--template is required for template mode",
		},
		{
			name:        "template not allowed for text mode",
			out:         config.OutModeText,
			template:    "test",
			errContains: "--template is only allowed with template mode",
		},
		{
			name:        "template not allowed for yaml mode",
			out:         config.OutModeYaml,
			template:    "test",
			errContains: "--template is only allowed with template mode",
		},
		{
			name:        "template not allowed for id mode",
			out:         config.OutModeID,
			template:    "test",
			errContains: "--template is only allowed with template mode",
		},
		{
			name:        "template not allowed for idlist mode",
			out:         config.OutModeIDList,
			template:    "test",
			errContains: "--template is only allowed with template mode",
		},
		{
			name:        "template not allowed for markdown mode",
			out:         config.OutModeMarkdown,
			template:    "test",
			errContains: "--template is only allowed with template mode",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{
				Out:      string(tc.out),
				Template: tc.template,
			}
			var got bytes.Buffer
			err := c.Run(&got, file, file)
			assert.Error(t, err)
			assert.Contains(t, err.Error(), tc.errContains)
		})
	}
}

const defaultReproducedTemplate = `# Objdiff Summary: {{ .Left }} <-> {{ .Right }}

{{ if not .HasDiff -}}
No changes.
{{ else -}}
| **add** | **change** | **destroy** |
| :---: | :---: | :---: |
| {{ .Stats.Add }} | {{ .Stats.Change }} | {{ .Stats.Destroy }} |
{{ range .Diffs }}
<details>
<summary><b>{{ .DiffType }}</b> <code>{{ .ID }}</code></summary>

` + "``` diff\n" + `{{ .Diff }}` + "```\n" + `
</details>
{{ end -}}
{{ end }}`

func TestTemplateMode_Render(t *testing.T) {
	const (
		manifest1 = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
data:
  os: debian`
		manifest2 = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
data:
  os: ubuntu`
	)

	dir := t.TempDir()
	leftFile := filepath.Join(dir, "left.yml")
	rightFile := filepath.Join(dir, "right.yml")
	require.NoError(t, os.WriteFile(leftFile, []byte(manifest1), 0o644))
	require.NoError(t, os.WriteFile(rightFile, []byte(manifest2), 0o644))

	tmplFile := filepath.Join(dir, "template.tmpl")
	require.NoError(t, os.WriteFile(tmplFile, []byte("FILE: {{ .Stats.Change }} changes"), 0o644))

	var defaultDiffBuf bytes.Buffer
	assert.ErrorIs(t, (&config.Config{Out: string(config.OutModeMarkdown)}).Run(&defaultDiffBuf, leftFile, rightFile), config.ErrDiffFound)

	var defaultNoDiffBuf bytes.Buffer
	assert.NoError(t, (&config.Config{Out: string(config.OutModeMarkdown)}).Run(&defaultNoDiffBuf, leftFile, leftFile))

	for _, tc := range []struct {
		name        string
		left, right string
		template    string
		wantErr     error
		want        string
	}{
		{
			name:      "reproduce default markdown output on diff",
			left:      leftFile,
			right:     rightFile,
			template:  defaultReproducedTemplate,
			wantErr:   config.ErrDiffFound,
			want:      defaultDiffBuf.String(),
		},
		{
			name:      "reproduce default markdown output on nodiff",
			left:      leftFile,
			right:     leftFile,
			template:  defaultReproducedTemplate,
			wantErr:   nil,
			want:      defaultNoDiffBuf.String(),
		},
		{
			name:      "read template from file with @",
			left:      leftFile,
			right:     rightFile,
			template:  "@" + tmplFile,
			wantErr:   config.ErrDiffFound,
			want:      "FILE: 1 changes",
		},
		{
			name:      "escape @ with @@",
			left:      leftFile,
			right:     rightFile,
			template:  "@@at-sign: {{ .Stats.Change }}",
			wantErr:   config.ErrDiffFound,
			want:      "@at-sign: 1",
		},
		{
			name:      "sprig functions available",
			left:      leftFile,
			right:     rightFile,
			template:  `{{ upper "hello" }} | {{ repeat 3 "!" }} | {{ add .Stats.Change 10 }}`,
			wantErr:   config.ErrDiffFound,
			want:      "HELLO | !!! | 11",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{
				Out:      string(config.OutModeTemplate),
				Template: tc.template,
			}
			var got bytes.Buffer
			err := c.Run(&got, tc.left, tc.right)
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tc.want, got.String())
		})
	}
}

func TestTemplateMode_Errors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "dummy.yml")
	require.NoError(t, os.WriteFile(file, []byte(""), 0o644))

	for _, tc := range []struct {
		name        string
		template    string
		errContains string
	}{
		{
			name:        "error empty file path after @",
			template:    "@",
			errContains: "empty template file path",
		},
		{
			name:        "error reading nonexistent file",
			template:    "@/nonexistent/path/template.tmpl",
			errContains: "failed to read template file",
		},
		{
			name:        "error invalid template syntax",
			template:    "{{ .Unclosed",
			errContains: "failed to parse template",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{
				Out:      string(config.OutModeTemplate),
				Template: tc.template,
			}
			var got bytes.Buffer
			err := c.Run(&got, file, file)
			assert.Error(t, err)
			assert.Contains(t, err.Error(), tc.errContains)
		})
	}
}

func TestCombinedYqFiltersWithIndent(t *testing.T) {
	const (
		leftManifest = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
  resourceVersion: "1"
  managedFields:
    - manager: kubectl
  labels:
    app: web
    build: "100"
  annotations:
    rev: "1"
spec:
  replicas: 1
status:
  availableReplicas: 1
`
		rightManifest = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: default
  resourceVersion: "2"
  managedFields:
    - manager: helm
  labels:
    app: web
    build: "200"
  annotations:
    rev: "2"
spec:
  replicas: 2
status:
  availableReplicas: 2
`
	)

	dir := t.TempDir()
	leftFile := filepath.Join(dir, "left.yml")
	rightFile := filepath.Join(dir, "right.yml")
	require.NoError(t, os.WriteFile(leftFile, []byte(leftManifest), 0o600))
	require.NoError(t, os.WriteFile(rightFile, []byte(rightManifest), 0o600))

	c := &config.Config{
		Out:                 string(config.OutModeText),
		Indent:              4,
		Context:             3,
		Separator:           ">",
		IgnoreFields:        []string{"metadata.resourceVersion"},
		IgnoreLabels:        []string{"build"},
		IgnoreAnnotations:   []string{"rev"},
		IgnoreManagedFields: true,
		IgnoreStatus:        true,
	}
	var got bytes.Buffer
	err := c.Run(&got, leftFile, rightFile)
	assert.ErrorIs(t, err, config.ErrDiffFound)
	out := got.String()
	assert.Contains(t, out, "-    replicas: 1")
	assert.Contains(t, out, "+    replicas: 2")
	assert.NotContains(t, out, "resourceVersion")
	assert.NotContains(t, out, "managedFields")
	assert.NotContains(t, out, "build")
	assert.NotContains(t, out, "rev")
	assert.NotContains(t, out, "availableReplicas")
}

func TestCombinedLineFilterAndYqFilter(t *testing.T) {
	const (
		leftManifest = `apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
  namespace: default
  labels:
    env: dev
data:
  a: "1"
status:
  phase: Active
`
		rightManifest = `apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
  namespace: default
  labels:
    env: prod
data:
  a: "2"
status:
  phase: Terminating
`
	)

	dir := t.TempDir()
	leftFile := filepath.Join(dir, "left.yml")
	rightFile := filepath.Join(dir, "right.yml")
	require.NoError(t, os.WriteFile(leftFile, []byte(leftManifest), 0o600))
	require.NoError(t, os.WriteFile(rightFile, []byte(rightManifest), 0o600))

	// Stripping the parent key line "^data:" would produce invalid YAML if LineFilter ran before YqFilter.
	for _, tc := range []struct {
		name           string
		ignoreLines    []string
		ignoreFields   []string
		ignoreLabels   []string
		ignoreStatus   bool
		wantContains   []string
		wantNotContain []string
	}{
		{
			name:           "line filter on parent key with ignore-status",
			ignoreLines:    []string{"^data:"},
			ignoreStatus:   true,
			wantContains:   []string{`-  a: "1"`, `+  a: "2"`},
			wantNotContain: []string{"status:", "Terminating"},
		},
		{
			name:           "line filter on parent key with ignore-field",
			ignoreLines:    []string{"^data:"},
			ignoreFields:   []string{"status.phase"},
			wantContains:   []string{`-  a: "1"`, `+  a: "2"`},
			wantNotContain: []string{"Active", "Terminating"},
		},
		{
			name:           "line filter on parent key with ignore-label and ignore-status",
			ignoreLines:    []string{"^data:"},
			ignoreLabels:   []string{"env"},
			ignoreStatus:   true,
			wantContains:   []string{`-  a: "1"`, `+  a: "2"`},
			wantNotContain: []string{"env:", "Terminating"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &config.Config{
				Out:                 string(config.OutModeText),
				Indent:              2,
				Context:             3,
				Separator:           ">",
				IgnoreMatchingLines: tc.ignoreLines,
				IgnoreFields:        tc.ignoreFields,
				IgnoreLabels:        tc.ignoreLabels,
				IgnoreStatus:        tc.ignoreStatus,
			}
			var got bytes.Buffer
			err := c.Run(&got, leftFile, rightFile)
			assert.ErrorIs(t, err, config.ErrDiffFound)
			out := got.String()
			for _, s := range tc.wantContains {
				assert.Contains(t, out, s)
			}
			for _, s := range tc.wantNotContain {
				assert.NotContains(t, out, s)
			}
		})
	}
}

