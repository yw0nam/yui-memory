package vault

import (
	"bytes"
	"math"
	"path"
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"

	"github.com/yw0nam/yui-memory/internal/model"
)

type parsedMarkdown struct {
	doc         *yaml.Node
	mapping     *yaml.Node
	frontmatter model.Frontmatter
	body        string
}

var wikilinkRe = regexp.MustCompile(`\[\[([^\[\]\n]+)\]\]`)

var knownFrontmatterKeys = map[string]struct{}{
	"id":              {},
	"title":           {},
	"tags":            {},
	"created_at":      {},
	"updated_at":      {},
	"occurred_at":     {},
	"valid_at":        {},
	"invalid_at":      {},
	"supersedes":      {},
	"recall_policy":   {},
	"affect_pad":      {},
	"affect_resolved": {},
	"resolution_note": {},
	"triggers":        {},
	"priority":        {},
	"due_at":          {},
	"status":          {},
}

func normalizeText(s string) string {
	return norm.NFKC.String(s)
}

func parseMarkdownInLocation(data []byte, loc *time.Location) (parsedMarkdown, error) {
	content := strings.TrimPrefix(string(data), "\uFEFF")
	if !strings.HasPrefix(content, "---\n") && !strings.HasPrefix(content, "---\r\n") {
		return parsedMarkdown{body: content}, nil
	}

	lineStart := strings.IndexByte(content, '\n') + 1
	pos := lineStart
	for pos <= len(content) {
		nl := strings.IndexByte(content[pos:], '\n')
		var line string
		var next int
		if nl < 0 {
			line = content[pos:]
			next = len(content)
		} else {
			line = content[pos : pos+nl]
			next = pos + nl + 1
		}
		if strings.TrimSuffix(line, "\r") == "---" {
			yamlText := content[lineStart:pos]
			body := content[next:]
			if strings.TrimSpace(yamlText) == "" {
				return parsedMarkdown{body: body}, nil
			}
			return parseFrontmatter(content, yamlText, body, loc)
		}
		if nl < 0 {
			break
		}
		pos = next
	}
	return parsedMarkdown{body: content}, nil
}

func parseFrontmatter(fullContent, yamlText, body string, loc *time.Location) (parsedMarkdown, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
		return parsedMarkdown{}, model.ErrInvalidFrontmatter
	}
	var mapping *yaml.Node
	if doc.Kind == yaml.DocumentNode && len(doc.Content) > 0 {
		mapping = doc.Content[0]
	}
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return parsedMarkdown{body: fullContent}, nil
	}
	var fm model.Frontmatter
	var tagsNode *yaml.Node
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Kind == yaml.ScalarNode && mapping.Content[i].Value == "tags" {
			tagsNode = mapping.Content[i+1]
			break
		}
	}
	decodeMapping := mapping
	if tagsNode != nil {
		decodeMapping = mappingWithoutKey(mapping, "tags")
	}
	decodeMapping = normalizeLocalTimeFields(decodeMapping, loc)
	if err := decodeMapping.Decode(&fm); err != nil {
		return parsedMarkdown{}, model.ErrInvalidFrontmatter
	}
	if tagsNode != nil {
		tags, err := decodeTagsNode(tagsNode)
		if err != nil {
			return parsedMarkdown{}, model.ErrInvalidFrontmatter
		}
		fm.Tags = tags
	}
	if !validStoredFrontmatter(fm) {
		return parsedMarkdown{}, model.ErrInvalidFrontmatter
	}
	return parsedMarkdown{
		doc:         &doc,
		mapping:     mapping,
		frontmatter: fm,
		body:        body,
	}, nil
}

func mappingWithoutKey(mapping *yaml.Node, key string) *yaml.Node {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: mapping.Tag}
	if out.Tag == "" {
		out.Tag = "!!map"
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Kind == yaml.ScalarNode && mapping.Content[i].Value == key {
			continue
		}
		out.Content = append(out.Content, mapping.Content[i], mapping.Content[i+1])
	}
	return out
}

func decodeTagsNode(node *yaml.Node) ([]string, error) {
	if node == nil {
		return nil, nil
	}
	switch node.Kind {
	case yaml.AliasNode:
		if node.Alias == nil {
			return nil, model.ErrInvalidFrontmatter
		}
		return decodeTagsNode(node.Alias)
	case yaml.ScalarNode:
		if node.Tag == "!!null" || node.Value == "" {
			return nil, nil
		}
		return []string{node.Value}, nil
	case yaml.SequenceNode:
		var tags []string
		if err := node.Decode(&tags); err != nil {
			return nil, err
		}
		return tags, nil
	default:
		return nil, model.ErrInvalidFrontmatter
	}
}

func applyFrontmatterDefaults(fm *model.Frontmatter, relPath, body string) {
	if fm.ID == "" {
		fm.ID = "path:" + relPath
	}
	if strings.TrimSpace(fm.Title) == "" {
		fm.Title = deriveTitle(body, relPath)
	}
	if fm.RecallPolicy == "" {
		fm.RecallPolicy = model.RecallPolicyNormal
	}
	fm.Triggers = normalizeTriggers(fm.Triggers)
	if fm.ResolutionNote != "" {
		resolved := true
		fm.AffectResolved = &resolved
	}
}

func deriveTitle(body, relPath string) string {
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if strings.HasPrefix(trimmed, "# ") {
			title := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if title != "" {
				return title
			}
		}
	}
	base := path.Base(relPath)
	if ext := path.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	if base != "" && base != "." && base != "/" {
		return base
	}
	return relPath
}

func normalizeTriggers(input []string) []string {
	if len(input) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(input))
	out := make([]string, 0, len(input))
	for _, raw := range input {
		trigger := strings.TrimSpace(normalizeText(raw))
		if trigger == "" {
			continue
		}
		if _, ok := seen[trigger]; ok {
			continue
		}
		seen[trigger] = struct{}{}
		out = append(out, trigger)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func extractWikilinks(body string) []model.Wikilink {
	matches := wikilinkRe.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	links := make([]model.Wikilink, 0, len(matches))
	for _, match := range matches {
		inner := match[1]
		var alias string
		if idx := strings.IndexByte(inner, '|'); idx >= 0 {
			alias = strings.TrimSpace(inner[idx+1:])
			inner = inner[:idx]
		}
		var heading string
		if idx := strings.IndexByte(inner, '#'); idx >= 0 {
			heading = strings.TrimSpace(inner[idx+1:])
			inner = inner[:idx]
		}
		links = append(links, model.Wikilink{
			Raw:     match[0],
			Target:  strings.TrimSpace(inner),
			Alias:   alias,
			Heading: heading,
		})
	}
	return links
}

func renderMarkdown(existing *parsedMarkdown, fm model.Frontmatter, body string) ([]byte, error) {
	rawFM, err := yaml.Marshal(&fm)
	if err != nil {
		return nil, model.ErrInvalidFrontmatter
	}
	var newDoc yaml.Node
	if err := yaml.Unmarshal(rawFM, &newDoc); err != nil {
		return nil, model.ErrInvalidFrontmatter
	}
	var newMap *yaml.Node
	if newDoc.Kind == yaml.DocumentNode && len(newDoc.Content) > 0 {
		newMap = newDoc.Content[0]
	}
	if newMap == nil || newMap.Kind != yaml.MappingNode {
		newMap = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}

	mapping := newMap
	if existing != nil && existing.mapping != nil {
		mapping = mergeFrontmatterMapping(existing.mapping, newMap)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(mapping); err != nil {
		return nil, model.ErrInvalidFrontmatter
	}
	if err := enc.Close(); err != nil {
		return nil, model.ErrInvalidFrontmatter
	}
	yamlBytes := bytes.TrimPrefix(buf.Bytes(), []byte("---\n"))
	if len(yamlBytes) > 0 && yamlBytes[len(yamlBytes)-1] != '\n' {
		yamlBytes = append(yamlBytes, '\n')
	}

	var out bytes.Buffer
	out.WriteString("---\n")
	out.Write(yamlBytes)
	out.WriteString("---\n")
	out.WriteString(body)
	return out.Bytes(), nil
}

func mergeFrontmatterMapping(existing, updated *yaml.Node) *yaml.Node {
	merged := &yaml.Node{
		Kind:        yaml.MappingNode,
		Tag:         "!!map",
		Style:       existing.Style,
		HeadComment: existing.HeadComment,
		LineComment: existing.LineComment,
		FootComment: existing.FootComment,
	}
	updatedValues := make(map[string]*yaml.Node, len(updated.Content)/2)
	for i := 0; i+1 < len(updated.Content); i += 2 {
		updatedValues[updated.Content[i].Value] = updated.Content[i+1]
	}
	present := make(map[string]bool, len(updated.Content)/2)
	for i := 0; i+1 < len(existing.Content); i += 2 {
		key := existing.Content[i]
		value := existing.Content[i+1]
		if _, known := knownFrontmatterKeys[key.Value]; known && key.Kind == yaml.ScalarNode {
			if newValue, ok := updatedValues[key.Value]; ok && !present[key.Value] {
				merged.Content = append(merged.Content, key, newValue)
				present[key.Value] = true
			}
			continue
		}
		merged.Content = append(merged.Content, key, value)
	}
	for i := 0; i+1 < len(updated.Content); i += 2 {
		key := updated.Content[i]
		value := updated.Content[i+1]
		if present[key.Value] {
			continue
		}
		merged.Content = append(merged.Content, key, value)
		present[key.Value] = true
	}
	return merged
}

func validRecallPolicy(p model.RecallPolicy) bool {
	switch p {
	case model.RecallPolicyNormal,
		model.RecallPolicyScopedImplicit,
		model.RecallPolicyScopedExplicit,
		model.RecallPolicyAskFirst:
		return true
	default:
		return false
	}
}

func validProspectiveStatus(s model.ProspectiveStatus) bool {
	switch s {
	case model.ProspectiveStatusOpen,
		model.ProspectiveStatusCompleted,
		model.ProspectiveStatusCancelled,
		model.ProspectiveStatusSnoozed:
		return true
	default:
		return false
	}
}

func validAffectPAD(a *model.AffectPAD) bool {
	if a == nil {
		return true
	}
	values := []float64{a.Pleasure, a.Arousal, a.Dominance}
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < -1 || v > 1 {
			return false
		}
	}
	return true
}

func validStoredFrontmatter(fm model.Frontmatter) bool {
	if fm.RecallPolicy != "" && !validRecallPolicy(fm.RecallPolicy) {
		return false
	}
	if fm.Status != "" && !validProspectiveStatus(fm.Status) {
		return false
	}
	return validAffectPAD(fm.AffectPAD)
}

func validateWriteFrontmatter(fm model.Frontmatter) error {
	if fm.RecallPolicy != "" && !validRecallPolicy(fm.RecallPolicy) {
		return model.ErrInvalidInput
	}
	if fm.Status != "" && !validProspectiveStatus(fm.Status) {
		return model.ErrInvalidInput
	}
	if !validAffectPAD(fm.AffectPAD) {
		return model.ErrInvalidInput
	}
	return nil
}
