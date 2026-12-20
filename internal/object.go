package internal

import (
	"strings"
)

// ObjectHeader is a seed of the Object ID.
type ObjectHeader struct {
	APIVersion string     `yaml:"apiVersion"`
	Kind       string     `yaml:"kind"`
	Metadata   ObjectMeta `yaml:"metadata"`
}

type ObjectMeta struct {
	Namespace string `yaml:"namespace"`
	Name      string `yaml:"name"`
}

// escapeSep escapes backslashes and occurrences of sep within a field value
// so that joining header fields with sep in IntoID remains injective and cannot
// produce colliding Object IDs when a Kubernetes field contains the separator.
func escapeSep(s, sep string) string {
	if sep == "" {
		return s
	}
	if strings.Contains(s, `\`) {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	if sep != `\` && strings.Contains(s, sep) {
		s = strings.ReplaceAll(s, sep, `\`+sep)
	}
	return s
}

// IntoID builds the unique Object ID "<apiVersion><sep><kind><sep><namespace><sep><name>",
// escaping backslashes and separator occurrences inside each component to prevent ID collisions.
func (s ObjectHeader) IntoID(sep string) string {
	return strings.Join([]string{
		escapeSep(s.APIVersion, sep),
		escapeSep(s.Kind, sep),
		escapeSep(s.Metadata.Namespace, sep),
		escapeSep(s.Metadata.Name, sep),
	}, sep)
}

type Object struct {
	Header ObjectHeader
	Body   string
}
