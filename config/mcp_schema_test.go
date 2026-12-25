package config_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/berquerant/k8s-object-diff-go/config"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeSchemaEdgeCases(t *testing.T) {
	t.Run("nil schema is no-op", func(t *testing.T) {
		assert.NotPanics(t, func() {
			config.NormalizeSchema(nil)
		})
	})

	t.Run("single element Types collapses to Type", func(t *testing.T) {
		s := &jsonschema.Schema{Types: []string{"string"}}
		config.NormalizeSchema(s)
		assert.Equal(t, "string", s.Type)
		assert.Nil(t, s.Types)
		assert.Nil(t, s.AnyOf)
	})

	t.Run("existing anyOf is preserved without overwriting", func(t *testing.T) {
		existing := []*jsonschema.Schema{{Type: "string"}, {Type: "number"}}
		s := &jsonschema.Schema{
			Types: []string{"null", "string"},
			AnyOf: existing,
		}
		config.NormalizeSchema(s)
		assert.Equal(t, existing, s.AnyOf)
		assert.Equal(t, []string{"null", "string"}, s.Types)
	})

	t.Run("cyclic schema terminates safely", func(t *testing.T) {
		s := &jsonschema.Schema{Types: []string{"null", "object"}}
		s.Properties = map[string]*jsonschema.Schema{"self": s}
		assert.NotPanics(t, func() {
			config.NormalizeSchema(s)
		})
	})
}

func TestNormalizeSchemaSplitsNullableTypes(t *testing.T) {
	minZero := 0.0
	s := &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"tags": {
				Title:       "Tags",
				Description: "List of tags",
				Types:       []string{"null", "array"},
				Items:       &jsonschema.Schema{Type: "string"},
			},
			"headingLevel": {
				Description: "Highest heading level",
				Types:       []string{"null", "integer"},
				Minimum:     &minZero,
			},
		},
	}

	config.NormalizeSchema(s)

	raw, err := json.Marshal(s)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got))

	props := got["properties"].(map[string]any)
	tags := props["tags"].(map[string]any)
	assert.Equal(t, "Tags", tags["title"])
	assert.Equal(t, "List of tags", tags["description"])
	assert.Nil(t, tags["type"])
	assert.Nil(t, tags["items"])
	assert.Equal(t, []any{
		map[string]any{"type": "null"},
		map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	}, tags["anyOf"])

	heading := props["headingLevel"].(map[string]any)
	assert.Equal(t, "Highest heading level", heading["description"])
	assert.Nil(t, heading["type"])
	assert.Nil(t, heading["minimum"])
	assert.Equal(t, []any{
		map[string]any{"type": "null"},
		map[string]any{"type": "integer", "minimum": float64(0)},
	}, heading["anyOf"])
}

func TestNormalizeSchemaValidation(t *testing.T) {
	minZero := 0.0
	s := &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"items": {
				Types: []string{"null", "array"},
				Items: &jsonschema.Schema{Type: "string"},
			},
			"level": {
				Types:   []string{"null", "integer"},
				Minimum: &minZero,
			},
		},
	}
	config.NormalizeSchema(s)
	resolved, err := s.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	require.NoError(t, err)

	assert.NoError(t, resolved.Validate(map[string]any{"items": nil, "level": nil}))
	assert.NoError(t, resolved.Validate(map[string]any{"items": []any{"a", "b"}, "level": 2}))
	assert.Error(t, resolved.Validate(map[string]any{"items": "not-an-array"}))
	assert.Error(t, resolved.Validate(map[string]any{"items": []any{123}}))
	assert.Error(t, resolved.Validate(map[string]any{"level": -1}))
}

func checkSchemaProperty(subPath string, pVal any) []string {
	if b, isBool := pVal.(bool); isBool {
		return []string{fmt.Sprintf("%s is boolean schema (%v)", subPath, b)}
	}
	pMap, isMap := pVal.(map[string]any)
	if !isMap {
		return nil
	}
	var issues []string
	if !hasSchemaTypeKeyword(pMap) {
		issues = append(issues, fmt.Sprintf("%s has no type/anyOf/oneOf/allOf/$ref: %v", subPath, pMap))
	}
	return append(issues, findSchemaIssues(subPath, pVal)...)
}

func hasSchemaTypeKeyword(m map[string]any) bool {
	for _, k := range []string{"type", "anyOf", "oneOf", "allOf", "$ref"} {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

func findSchemaIssues(path string, val any) []string {
	switch v := val.(type) {
	case bool:
		return []string{fmt.Sprintf("%s is boolean schema (%v)", path, v)}
	case map[string]any:
		var issues []string
		if len(v) == 0 {
			issues = append(issues, fmt.Sprintf("%s is empty schema {}", path))
		}
		if tArr, isArr := v["type"].([]any); isArr {
			issues = append(issues, fmt.Sprintf("%s has array type %v (use anyOf single-type branches)", path, tArr))
		}
		if props, ok := v["properties"].(map[string]any); ok {
			for pName, pVal := range props {
				issues = append(issues, checkSchemaProperty(path+"."+pName, pVal)...)
			}
		}
		if items, hasItems := v["items"]; hasItems {
			issues = append(issues, findSchemaIssues(path+"[]", items)...)
		}
		for _, keyword := range []string{"anyOf", "oneOf", "allOf"} {
			if branches, ok := v[keyword].([]any); ok {
				for i, branch := range branches {
					issues = append(issues, findSchemaIssues(fmt.Sprintf("%s.%s[%d]", path, keyword, i), branch)...)
				}
			}
		}
		return issues
	}
	return nil
}

func TestMCPToolSchemas(t *testing.T) {
	ctx := context.Background()
	var cfg config.Config
	server := cfg.NewMCPServer()

	client := mcp.NewClient(&mcp.Implementation{
		Name:    "schema-client",
		Version: "1.0.0",
	}, nil)

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	go func() {
		_ = server.Run(ctx, serverTransport)
	}()

	clientSession, err := client.Connect(ctx, clientTransport, nil)
	require.NoError(t, err)
	defer clientSession.Close()

	listRes, err := clientSession.ListTools(ctx, nil)
	require.NoError(t, err)
	require.Len(t, listRes.Tools, 1)

	var allIssues []string
	for _, tool := range listRes.Tools {
		require.NotNil(t, tool.InputSchema)
		var inMap any
		inJSON, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(inJSON, &inMap))
		allIssues = append(allIssues, findSchemaIssues(tool.Name+"(IN)", inMap)...)

		require.NotNil(t, tool.OutputSchema)
		var outMap any
		outJSON, err := json.Marshal(tool.OutputSchema)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(outJSON, &outMap))
		allIssues = append(allIssues, findSchemaIssues(tool.Name+"(OUT)", outMap)...)
	}

	for _, issue := range allIssues {
		t.Logf("SCHEMA ISSUE: %s", issue)
	}
	assert.Empty(t, allIssues, "all registered MCP tools must have strictly-typed schemas without array types")

	t.Run("accepts explicit null for nullable parameters", func(t *testing.T) {
		const manifest = `apiVersion: v1
kind: ConfigMap
metadata:
  name: test
  namespace: default
data:
  key: value`
		res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
			Name: "diff_k8s_manifests",
			Arguments: map[string]any{
				"left":                 manifest,
				"right":                manifest,
				"context":              nil,
				"indent":               nil,
				"markdownHeadingLevel": nil,
				"ignoreMatchingLines":  nil,
				"ignoreFields":         nil,
				"ignoreLabels":         nil,
				"ignoreAnnotations":    nil,
			},
		})
		require.NoError(t, err)
		require.NotNil(t, res)
		assert.False(t, res.IsError)
	})
}
