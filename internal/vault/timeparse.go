package vault

import (
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

var frontmatterTimeKeys = map[string]struct{}{
	"created_at":  {},
	"updated_at":  {},
	"occurred_at": {},
	"valid_at":    {},
	"invalid_at":  {},
	"due_at":      {},
}

var localDatetimeLayouts = []string{
	"2006-01-02T15:04",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02 15:04",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04:05.999999999",
}

func normalizeLocalTimeFields(mapping *yaml.Node, loc *time.Location) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return mapping
	}
	if loc == nil {
		loc = time.UTC
	}
	var cloned *yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		kNode, vNode := mapping.Content[i], mapping.Content[i+1]
		if kNode.Kind != yaml.ScalarNode || vNode.Kind != yaml.ScalarNode {
			continue
		}
		if _, ok := frontmatterTimeKeys[kNode.Value]; !ok {
			continue
		}
		normalized, ok := normalizeLocalDatetimeValue(vNode.Value, loc)
		if !ok {
			continue
		}
		if cloned == nil {
			cloned = cloneMappingShallow(mapping)
		}
		replacement := *vNode
		replacement.Tag = "!!timestamp"
		replacement.Style = 0
		replacement.Value = normalized
		cloned.Content[i+1] = &replacement
	}
	if cloned != nil {
		return cloned
	}
	return mapping
}

func cloneMappingShallow(mapping *yaml.Node) *yaml.Node {
	tag := mapping.Tag
	if tag == "" {
		tag = "!!map"
	}
	content := make([]*yaml.Node, len(mapping.Content))
	copy(content, mapping.Content)
	return &yaml.Node{
		Kind:    yaml.MappingNode,
		Tag:     tag,
		Content: content,
	}
}

func normalizeLocalDatetimeValue(raw string, loc *time.Location) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasSuffix(trimmed, "Z") || strings.HasSuffix(trimmed, "z") {
		return "", false
	}
	if len(trimmed) > 10 && strings.ContainsAny(trimmed[10:], "+") {
		return "", false
	}
	for _, layout := range localDatetimeLayouts {
		parsed, err := time.ParseInLocation(layout, trimmed, loc)
		if err == nil {
			return parsed.UTC().Format(time.RFC3339), true
		}
	}
	return "", false
}
