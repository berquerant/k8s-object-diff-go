package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/berquerant/k8s-object-diff-go/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// DiffToolParams defines the input parameters for the diff_k8s_manifests tool.
type DiffToolParams struct {
	Left                 string   `json:"left" jsonschema:"left manifest YAML content"`
	Right                string   `json:"right" jsonschema:"right manifest YAML content"`
	Out                  string   `json:"out,omitempty" jsonschema:"output format: text, yaml, id, idlist, markdown, template (default: text)"`
	Context              *int     `json:"context,omitempty" jsonschema:"number of diff context lines (default: 3)"`
	Separator            string   `json:"separator,omitempty" jsonschema:"object id separator (default: >)"`
	Indent               *int     `json:"indent,omitempty" jsonschema:"yaml indent, 1-16 (default: 2)"`
	Verbose              bool     `json:"verbose,omitempty" jsonschema:"enable verbose output; annotate diff type and display summary"`
	MarkdownHeadingLevel *uint    `json:"markdownHeadingLevel,omitempty" jsonschema:"highest heading level in markdown, 1-6 (default: 1)"`
	MarkdownTitle        string   `json:"markdownTitle,omitempty" jsonschema:"title template in markdown format (default: 'Objdiff Summary: {{ .LEFT_FILE }} <-> {{ .RIGHT_FILE }}')"`
	Template             string   `json:"template,omitempty" jsonschema:"template string for template output mode"`
	IgnoreMatchingLines  []string `json:"ignoreMatchingLines,omitempty" jsonschema:"ignore lines matching regexp"`
	IgnoreFields         []string `json:"ignoreFields,omitempty" jsonschema:"ignore field by path or yq expression"`
	IgnoreLabels         []string `json:"ignoreLabels,omitempty" jsonschema:"ignore label by key"`
	IgnoreAnnotations    []string `json:"ignoreAnnotations,omitempty" jsonschema:"ignore annotation by key"`
	IgnoreManagedFields  bool     `json:"ignoreManagedFields,omitempty" jsonschema:"ignore metadata.managedFields"`
	IgnoreStatus         bool     `json:"ignoreStatus,omitempty" jsonschema:"ignore status field"`
}

// DiffToolResult defines the output of the diff_k8s_manifests tool.
type DiffToolResult struct {
	Diff    string `json:"diff" jsonschema:"the formatted diff output"`
	HasDiff bool   `json:"hasDiff" jsonschema:"true if differences were found"`
}

// NewMCPServer creates and returns a configured MCP Server for objdiff.
func (c *Config) NewMCPServer() *mcp.Server {
	s := mcp.NewServer(
		&mcp.Implementation{
			Name:    "objdiff",
			Version: version.GetVersion(),
		},
		nil,
	)

	tool := &mcp.Tool{
		Name:        "diff_k8s_manifests",
		Description: "Compare Kubernetes manifests by object ID and return structured diff results in text, yaml, id, idlist, markdown, or template format.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  new(false),
		},
	}
	if schema, err := inferNormalizedSchema[DiffToolParams](false); err == nil && schema != nil {
		tool.InputSchema = schema
	}
	if schema, err := inferNormalizedSchema[DiffToolResult](true); err == nil && schema != nil {
		tool.OutputSchema = schema
	}

	mcp.AddTool(s, tool, func(ctx context.Context, req *mcp.CallToolRequest, params DiffToolParams) (*mcp.CallToolResult, DiffToolResult, error) {
		res, err := c.runDiffTool(ctx, params)
		if err != nil {
			return nil, DiffToolResult{}, err
		}
		return nil, res, nil
	})

	return s
}

// RunMCP starts the MCP server over stdio.
func (c *Config) RunMCP(ctx context.Context) error {
	s := c.NewMCPServer()
	t := &mcp.StdioTransport{}
	return s.Run(ctx, t)
}

const maxMCPOutputBytes = 50 * 1024 * 1024 // 50MB

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.limit {
		return 0, fmt.Errorf("output exceeds maximum allowed size of %d bytes", l.limit)
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}

func (c *Config) runDiffTool(ctx context.Context, params DiffToolParams) (DiffToolResult, error) {
	// Create a deep copy of config and apply param overrides
	cfg := c.Clone()
	cfg.MCP = true
	cfg.DiffCommand = "" // Always use builtin differ in MCP mode to avoid subprocess/temp-file I/O

	if err := cfg.applyOverrides(params); err != nil {
		return DiffToolResult{}, err
	}

	if len(cfg.Labels) == 0 {
		cfg.Labels = []string{"left", "right"}
	}

	buf := &limitedBuffer{limit: maxMCPOutputBytes}
	err := cfg.runWithReaders(ctx, buf, strings.NewReader(params.Left), strings.NewReader(params.Right))
	hasDiff := false
	if err != nil {
		if errors.Is(err, ErrDiffFound) {
			hasDiff = true
		} else {
			return DiffToolResult{}, err
		}
	}

	return DiffToolResult{
		Diff:    buf.String(),
		HasDiff: hasDiff,
	}, nil
}

func (cfg *Config) applyOverrides(params DiffToolParams) error {
	isZeroDefaults := cfg.Separator == "" && cfg.Indent == 0 && cfg.Out == ""
	if cfg.Separator == "" {
		cfg.Separator = ">"
	}
	if cfg.Indent == 0 {
		cfg.Indent = 2
	}
	if params.Out != "" {
		cfg.Out = params.Out
		if cfg.OutMode() != OutModeTemplate && params.Template == "" {
			cfg.Template = ""
		}
	}
	if params.Context != nil {
		cfg.Context = *params.Context
	} else if isZeroDefaults && cfg.Context == 0 {
		cfg.Context = 3
	}
	if params.Separator != "" {
		cfg.Separator = params.Separator
	}
	if params.Indent != nil {
		if *params.Indent < 1 {
			return fmt.Errorf("invalid indent: %d (must be between 1 and %d)", *params.Indent, MaxIndent)
		}
		cfg.Indent = *params.Indent
	}
	if params.Verbose {
		cfg.Verbose = true
	}
	if params.MarkdownHeadingLevel != nil {
		if *params.MarkdownHeadingLevel == 0 {
			return fmt.Errorf("invalid markdown heading level: 0 (must be between 1 and %d)", MaxMarkdownHeadingLevel)
		}
		cfg.MarkdownHeadingLevel = *params.MarkdownHeadingLevel
	}
	if params.MarkdownTitle != "" {
		cfg.MarkdownTitle = params.MarkdownTitle
	}
	if params.Template != "" {
		cfg.Template = params.Template
	}
	cfg.IgnoreMatchingLines = append(cfg.IgnoreMatchingLines, params.IgnoreMatchingLines...)
	cfg.IgnoreFields = append(cfg.IgnoreFields, params.IgnoreFields...)
	cfg.IgnoreLabels = append(cfg.IgnoreLabels, params.IgnoreLabels...)
	cfg.IgnoreAnnotations = append(cfg.IgnoreAnnotations, params.IgnoreAnnotations...)
	if params.IgnoreManagedFields {
		cfg.IgnoreManagedFields = true
	}
	if params.IgnoreStatus {
		cfg.IgnoreStatus = true
	}
	return cfg.Validate()
}
