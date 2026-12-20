package config_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/berquerant/k8s-object-diff-go/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMCPServer(t *testing.T) {
	const (
		manifestLeft = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value1`
		manifestRight = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value2`
	)

	ctx := context.Background()
	var cfg config.Config
	server := cfg.NewMCPServer()

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "test-client",
		Version: "1.0.0",
	}, nil)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	sessionErrCh := make(chan error, 1)
	go func() {
		sessionErrCh <- server.Run(ctx, serverTransport)
	}()

	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer clientSession.Close()

	parseResult := func(res *mcp.CallToolResult) (config.DiffToolResult, error) {
		var toolResult config.DiffToolResult
		if res.StructuredContent != nil {
			b, err := json.Marshal(res.StructuredContent)
			if err != nil {
				return toolResult, err
			}
			if err := json.Unmarshal(b, &toolResult); err != nil {
				return toolResult, err
			}
			return toolResult, nil
		}
		if len(res.Content) > 0 {
			if textContent, ok := res.Content[0].(*mcp.TextContent); ok {
				if err := json.Unmarshal([]byte(textContent.Text), &toolResult); err != nil {
					return toolResult, err
				}
				return toolResult, nil
			}
		}
		return toolResult, nil
	}

	t.Run("list tools", func(t *testing.T) {
		tools, err := clientSession.ListTools(ctx, nil)
		require.NoError(t, err)
		require.NotNil(t, tools)
		require.Len(t, tools.Tools, 1)
		assert.Equal(t, "diff_k8s_manifests", tools.Tools[0].Name)
		assert.Equal(t, &mcp.ToolAnnotations{
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  new(false),
		}, tools.Tools[0].Annotations)
	})

	for _, tc := range []struct {
		name         string
		args         map[string]any
		wantDiff     bool
		wantContains []string
	}{
		{
			name: "call tool with manifest strings",
			args: map[string]any{
				"left":  manifestLeft,
				"right": manifestRight,
				"out":   "text",
			},
			wantDiff: true,
			wantContains: []string{
				"-  key: value1",
				"+  key: value2",
			},
		},
		{
			name: "call tool identical manifests",
			args: map[string]any{
				"left":  manifestLeft,
				"right": manifestLeft,
			},
			wantDiff: false,
		},
		{
			name: "call tool with markdown output",
			args: map[string]any{
				"left":  manifestLeft,
				"right": manifestRight,
				"out":   "markdown",
			},
			wantDiff: true,
			wantContains: []string{
				"Objdiff Summary: left <-> right",
			},
		},
		{
			name: "call tool with custom markdown title",
			args: map[string]any{
				"left":          manifestLeft,
				"right":         manifestRight,
				"out":           "markdown",
				"markdownTitle": "Custom Title: {{ .LEFT_FILE }} <=> {{ .RIGHT_FILE }}",
			},
			wantDiff: true,
			wantContains: []string{
				"Custom Title: left <=> right",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
				Name:      "diff_k8s_manifests",
				Arguments: tc.args,
			})
			require.NoError(t, err)
			require.NotNil(t, res)
			assert.False(t, res.IsError)

			toolResult, err := parseResult(res)
			require.NoError(t, err)
			assert.Equal(t, tc.wantDiff, toolResult.HasDiff)
			if !tc.wantDiff {
				assert.Empty(t, toolResult.Diff)
			}
			for _, sub := range tc.wantContains {
				assert.Contains(t, toolResult.Diff, sub)
			}
		})
	}

	for _, tc := range []struct {
		name      string
		args      map[string]any
		wantError bool
		checkDiff func(t *testing.T, res *mcp.CallToolResult)
	}{
		{
			name: "security: file path is not opened from filesystem",
			args: map[string]any{
				"left":  "../tests/diffs/left.yml",
				"right": "../tests/diffs/right.yml",
			},
			wantError: true,
		},
		{
			name: "security: reject template file reference in MCP",
			args: map[string]any{
				"left":     manifestLeft,
				"right":    manifestRight,
				"out":      "template",
				"template": "@/etc/passwd",
			},
			wantError: true,
		},
		{
			name: "security: template env function is omitted or non-leaking",
			args: map[string]any{
				"left":     manifestLeft,
				"right":    manifestRight,
				"out":      "template",
				"template": `Result: {{ env "PATH" }}`,
			},
			wantError: true,
		},
		{
			name: "security: reject yq injection via ignoreFields comma bypass",
			args: map[string]any{
				"left":         manifestLeft,
				"right":        manifestRight,
				"ignoreFields": []string{`del(.data), load_base64("/etc/passwd")`},
			},
			wantError: true,
		},
		{
			name: "security: reject yq envsubst injection via ignoreFields",
			args: map[string]any{
				"left":         manifestLeft,
				"right":        manifestRight,
				"ignoreFields": []string{`data), envsubst`},
			},
			wantError: true,
		},
		{
			name: "allow legitimate env label via ignoreLabels",
			args: map[string]any{
				"left":         manifestLeft,
				"right":        manifestRight,
				"ignoreLabels": []string{"env"},
			},
			wantError: false,
		},
		{
			name: "validation: reject negative context",
			args: map[string]any{
				"left":    manifestLeft,
				"right":   manifestRight,
				"context": -1,
			},
			wantError: true,
		},
		{
			name: "validation: reject unknown out mode",
			args: map[string]any{
				"left":  manifestLeft,
				"right": manifestRight,
				"out":   "nonexistent",
			},
			wantError: true,
		},
		{
			name: "validation: reject zero indent",
			args: map[string]any{
				"left":   manifestLeft,
				"right":  manifestRight,
				"indent": 0,
			},
			wantError: true,
		},
		{
			name: "validation: reject excessive indent",
			args: map[string]any{
				"left":   manifestLeft,
				"right":  manifestRight,
				"indent": 100,
			},
			wantError: true,
		},
		{
			name: "validation: reject zero markdownHeadingLevel",
			args: map[string]any{
				"left":                 manifestLeft,
				"right":                manifestRight,
				"out":                  "markdown",
				"markdownHeadingLevel": 0,
			},
			wantError: true,
		},
		{
			name: "validation: reject excessive markdownHeadingLevel",
			args: map[string]any{
				"left":                 manifestLeft,
				"right":                manifestRight,
				"out":                  "markdown",
				"markdownHeadingLevel": 1000,
			},
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
				Name:      "diff_k8s_manifests",
				Arguments: tc.args,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantError, res.IsError)
			if tc.checkDiff != nil && !res.IsError {
				tc.checkDiff(t, res)
			}
		})
	}
}

func TestMCPServerConfigImmutability(t *testing.T) {
	const (
		manifestLeft = `# comment to ignore
apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value1`
		manifestRight = `# comment to ignore
apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value2`
	)

	ctx := context.Background()
	baseCfg := config.Config{
		Labels:              []string{"original-left", "original-right"},
		IgnoreMatchingLines: []string{"^initial"},
		IgnoreFields:        []string{"initial.field"},
		IgnoreLabels:        []string{"initial-label"},
		IgnoreAnnotations:   []string{"initial-annotation"},
	}
	server := baseCfg.NewMCPServer()

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "immutability-client",
		Version: "1.0.0",
	}, nil)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() {
		_ = server.Run(ctx, serverTransport)
	}()

	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer clientSession.Close()

	for _, tc := range []struct {
		title string
		args  map[string]any
	}{
		{
			title: "override ignoreFields and matching lines",
			args: map[string]any{
				"left":                manifestLeft,
				"right":               manifestRight,
				"ignoreMatchingLines": []string{"^# comment"},
				"ignoreFields":        []string{"data.key"},
			},
		},
		{
			title: "override ignoreLabels and ignoreAnnotations",
			args: map[string]any{
				"left":              manifestLeft,
				"right":             manifestRight,
				"ignoreLabels":      []string{"app"},
				"ignoreAnnotations": []string{"build"},
			},
		},
	} {
		t.Run(tc.title, func(t *testing.T) {
			res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
				Name:      "diff_k8s_manifests",
				Arguments: tc.args,
			})
			require.NoError(t, err)
			assert.False(t, res.IsError)

			// Base config slices must remain completely unchanged across requests
			assert.Equal(t, []string{"original-left", "original-right"}, baseCfg.Labels)
			assert.Equal(t, []string{"^initial"}, baseCfg.IgnoreMatchingLines)
			assert.Equal(t, []string{"initial.field"}, baseCfg.IgnoreFields)
			assert.Equal(t, []string{"initial-label"}, baseCfg.IgnoreLabels)
			assert.Equal(t, []string{"initial-annotation"}, baseCfg.IgnoreAnnotations)
		})
	}
}

func TestMCPSecurityHardening(t *testing.T) {
	const (
		manifestLeft = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value1`
		manifestRight = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value2`
	)

	ctx := context.Background()
	// Configure an intentionally nonexistent external diff command;
	// MCP mode must ignore DiffCommand and use the builtin differ.
	baseCfg := config.Config{
		DiffCommand: "nonexistent-external-diff-cmd-xyz",
	}
	server := baseCfg.NewMCPServer()

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "security-client",
		Version: "1.0.0",
	}, nil)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() {
		_ = server.Run(ctx, serverTransport)
	}()

	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer clientSession.Close()

	t.Run("ignores inherited DiffCommand in MCP mode", func(t *testing.T) {
		res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "diff_k8s_manifests",
			Arguments: map[string]any{
				"left":  manifestLeft,
				"right": manifestRight,
			},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		assert.False(t, res.IsError)
	})

	t.Run("rejects unsafe or excessive template functions", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			template string
		}{
			{name: "excessive repeat", template: `{{ repeat 100000000 "A" }}`},
			{name: "excessive until", template: `{{ len (until 1000000) }}`},
			{name: "excessive untilStep", template: `{{ len (untilStep 0 1000000 1) }}`},
			{name: "excessive seq", template: `{{ seq 1000000 }}`},
			{name: "excessive indent", template: `{{ indent 10000000 "a" }}`},
			{name: "excessive nindent", template: `{{ nindent 10000000 "a" }}`},
			{name: "disabled randInt", template: `{{ randInt 0 10 }}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
					Name: "diff_k8s_manifests",
					Arguments: map[string]any{
						"left":     manifestLeft,
						"right":    manifestRight,
						"out":      "template",
						"template": tc.template,
					},
				})
				require.NoError(t, err)
				require.NotNil(t, res)
				assert.True(t, res.IsError)
			})
		}
	})
}

func TestMCPPreservesExplicitZeroContext(t *testing.T) {
	const (
		manifestLeft = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  a: "1"
  b: "2"
  c: "3"
  d: "4"`
		manifestRight = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  a: "1"
  b: "2"
  c: "changed"
  d: "4"`
	)

	ctx := context.Background()
	baseCfg := config.Config{
		Context:   0,
		Separator: ">",
		Indent:    2,
		Out:       "text",
	}
	server := baseCfg.NewMCPServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "ctx-client", Version: "1.0.0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() {
		_ = server.Run(ctx, serverTransport)
	}()
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer clientSession.Close()

	res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "diff_k8s_manifests",
		Arguments: map[string]any{
			"left":  manifestLeft,
			"right": manifestRight,
		},
	})
	require.NoError(t, err)
	assert.False(t, res.IsError)

	b, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var toolResult config.DiffToolResult
	require.NoError(t, json.Unmarshal(b, &toolResult))
	assert.True(t, toolResult.HasDiff)
	// With Context=0, unchanged surrounding lines should not appear in the diff hunk.
	assert.NotContains(t, toolResult.Diff, ` a: "1"`)
	assert.NotContains(t, toolResult.Diff, ` b: "2"`)
}

func TestMCPOverrideOutClearsInheritedTemplate(t *testing.T) {
	const (
		manifestLeft = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value1`
		manifestRight = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value2`
	)

	ctx := context.Background()
	baseCfg := config.Config{
		Out:      string(config.OutModeTemplate),
		Template: "{{ .Left }}",
	}
	server := baseCfg.NewMCPServer()
	client := mcp.NewClient(&mcp.Implementation{Name: "override-client", Version: "1.0.0"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() {
		_ = server.Run(ctx, serverTransport)
	}()
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer clientSession.Close()

	for _, tc := range []struct {
		name      string
		args      map[string]any
		wantError bool
	}{
		{
			name: "override to text clears inherited template",
			args: map[string]any{
				"left":  manifestLeft,
				"right": manifestRight,
				"out":   "text",
			},
			wantError: false,
		},
		{
			name: "override to markdown clears inherited template",
			args: map[string]any{
				"left":  manifestLeft,
				"right": manifestRight,
				"out":   "markdown",
			},
			wantError: false,
		},
		{
			name: "no out override keeps inherited template mode",
			args: map[string]any{
				"left":  manifestLeft,
				"right": manifestRight,
			},
			wantError: false,
		},
		{
			name: "override to text with explicit template still rejected",
			args: map[string]any{
				"left":     manifestLeft,
				"right":    manifestRight,
				"out":      "text",
				"template": "{{ .Right }}",
			},
			wantError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
				Name:      "diff_k8s_manifests",
				Arguments: tc.args,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantError, res.IsError)
		})
	}
}
