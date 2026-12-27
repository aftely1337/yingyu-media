package config

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// UpsertOnlineSourceYAML inserts or replaces one online source while retaining
// unrelated YAML nodes and comments.
func UpsertOnlineSourceYAML(data []byte, item OnlineSource) ([]byte, error) {
	id := strings.TrimSpace(item.ID)
	if id == "" {
		return nil, errors.New("在线源缺少 id")
	}
	root, err := decodeYAMLRoot(data)
	if err != nil {
		return nil, err
	}
	document := ensureDocumentMapping(root)
	sources, err := ensureSequenceValue(document, "online_sources")
	if err != nil {
		return nil, err
	}

	encoded := yaml.Node{}
	if err := encoded.Encode(item); err != nil {
		return nil, fmt.Errorf("encode online source: %w", err)
	}
	for index, node := range sources.Content {
		if yamlMappingString(node, "id") != id {
			continue
		}
		encoded.HeadComment = node.HeadComment
		encoded.LineComment = node.LineComment
		encoded.FootComment = node.FootComment
		sources.Content[index] = &encoded
		return yaml.Marshal(root)
	}
	sources.Content = append(sources.Content, &encoded)
	return yaml.Marshal(root)
}

// DeleteOnlineSourceYAML removes one online source by id.
func DeleteOnlineSourceYAML(data []byte, id string) ([]byte, bool, error) {
	id = strings.TrimSpace(id)
	root, err := decodeYAMLRoot(data)
	if err != nil {
		return nil, false, err
	}
	document := ensureDocumentMapping(root)
	sources, err := ensureSequenceValue(document, "online_sources")
	if err != nil {
		return nil, false, err
	}
	for index, node := range sources.Content {
		if yamlMappingString(node, "id") != id {
			continue
		}
		sources.Content = append(sources.Content[:index], sources.Content[index+1:]...)
		encoded, err := yaml.Marshal(root)
		return encoded, true, err
	}
	encoded, err := yaml.Marshal(root)
	return encoded, false, err
}

func decodeYAMLRoot(data []byte) (*yaml.Node, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}
	if root.Kind == 0 {
		root.Kind = yaml.DocumentNode
		root.Content = []*yaml.Node{{Kind: yaml.MappingNode}}
	}
	return &root, nil
}

func ensureSequenceValue(parent *yaml.Node, key string) (*yaml.Node, error) {
	for index := 0; index+1 < len(parent.Content); index += 2 {
		if parent.Content[index].Value != key {
			continue
		}
		value := parent.Content[index+1]
		if value.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("%s 必须是列表", key)
		}
		return value, nil
	}
	value := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	parent.Content = append(
		parent.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		value,
	)
	return value, nil
}

func yamlMappingString(node *yaml.Node, key string) string {
	if node == nil || node.Kind != yaml.MappingNode {
		return ""
	}
	for index := 0; index+1 < len(node.Content); index += 2 {
		if node.Content[index].Value == key {
			return strings.TrimSpace(node.Content[index+1].Value)
		}
	}
	return ""
}
