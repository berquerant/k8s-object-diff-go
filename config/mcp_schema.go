package config

import (
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
)

// inferNormalizedSchema infers a JSON schema for T and rewrites multi-type arrays
// (such as ["null", "array"]) into single-type anyOf branches for portability.
func inferNormalizedSchema[T any](isOutput bool) (*jsonschema.Schema, error) {
	rt := reflect.TypeFor[T]()
	if rt == reflect.TypeFor[any]() {
		if isOutput {
			return nil, nil
		}
		return &jsonschema.Schema{Type: "object"}, nil
	}
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}

	schema, err := jsonschema.ForType(rt, &jsonschema.ForOptions{})
	if err != nil {
		return nil, err
	}
	if schema != nil {
		normalizeSchemaNode(schema, make(map[*jsonschema.Schema]bool))
	}
	return schema, nil
}

// NormalizeSchema rewrites multi-type arrays (e.g. ["null", "string"]) into
// single-type anyOf branches in place while preserving null semantics and metadata.
func NormalizeSchema(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	normalizeSchemaNode(s, make(map[*jsonschema.Schema]bool))
}

func normalizeSchemaNode(s *jsonschema.Schema, visited map[*jsonschema.Schema]bool) {
	if s == nil || visited[s] {
		return
	}
	visited[s] = true

	normalizeSchemaMaps(visited, s.Defs, s.Definitions, s.Properties, s.PatternProperties, s.DependentSchemas, s.DependencySchemas)
	normalizeSchemaSlices(visited, s.PrefixItems, s.ItemsArray, s.AllOf, s.AnyOf, s.OneOf)
	normalizeSchemaPtrs(visited,
		s.Items,
		s.AdditionalItems,
		s.Contains,
		s.UnevaluatedItems,
		s.AdditionalProperties,
		s.PropertyNames,
		s.UnevaluatedProperties,
		s.Not,
		s.If,
		s.Then,
		s.Else,
		s.ContentSchema,
	)

	splitTypeArray(s)
}

func normalizeSchemaMaps(visited map[*jsonschema.Schema]bool, maps ...map[string]*jsonschema.Schema) {
	for _, m := range maps {
		for _, child := range m {
			normalizeSchemaNode(child, visited)
		}
	}
}

func normalizeSchemaSlices(visited map[*jsonschema.Schema]bool, slices ...[]*jsonschema.Schema) {
	for _, list := range slices {
		for _, child := range list {
			normalizeSchemaNode(child, visited)
		}
	}
}

func normalizeSchemaPtrs(visited map[*jsonschema.Schema]bool, ptrs ...*jsonschema.Schema) {
	for _, child := range ptrs {
		normalizeSchemaNode(child, visited)
	}
}

func splitTypeArray(s *jsonschema.Schema) {
	switch len(s.Types) {
	case 0:
		return
	case 1:
		s.Type = s.Types[0]
		s.Types = nil
		return
	}
	if len(s.AnyOf) > 0 {
		return
	}

	outer := jsonschema.Schema{
		ID:            s.ID,
		Schema:        s.Schema,
		Comment:       s.Comment,
		Defs:          s.Defs,
		Definitions:   s.Definitions,
		Anchor:        s.Anchor,
		DynamicAnchor: s.DynamicAnchor,
		Vocabulary:    s.Vocabulary,
		Title:         s.Title,
		Description:   s.Description,
		Default:       s.Default,
		Deprecated:    s.Deprecated,
		ReadOnly:      s.ReadOnly,
		WriteOnly:     s.WriteOnly,
		Examples:      s.Examples,
	}

	branch := *s
	branch.ID = ""
	branch.Schema = ""
	branch.Comment = ""
	branch.Defs = nil
	branch.Definitions = nil
	branch.Anchor = ""
	branch.DynamicAnchor = ""
	branch.Vocabulary = nil
	branch.Title = ""
	branch.Description = ""
	branch.Default = nil
	branch.Deprecated = false
	branch.ReadOnly = false
	branch.WriteOnly = false
	branch.Examples = nil
	branch.Type = ""
	branch.Types = nil
	branch.AnyOf = nil

	branches := make([]*jsonschema.Schema, 0, len(s.Types))
	for _, t := range s.Types {
		if t == "null" {
			branches = append(branches, &jsonschema.Schema{Type: "null"})
			continue
		}
		b := branch
		b.Type = t
		branches = append(branches, &b)
	}

	outer.AnyOf = branches
	*s = outer
}
