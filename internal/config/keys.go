package config

import (
	"fmt"
	"reflect"
	"strings"

	"go.yaml.in/yaml/v3"
)

// checkBooleans names the switch it rejects, which yaml type errors do not.
func checkBooleans(doc *yaml.Node) error {
	root := documentMapping(doc)
	if root == nil {
		return nil
	}
	for _, key := range []string{"check_images", "check_dockerfiles", "verify_image_tags"} {
		v := child(root, key)
		if v == nil || v.Tag == "!!null" {
			continue
		}
		if v.Kind != yaml.ScalarNode || v.Tag != "!!bool" {
			return fmt.Errorf("config: %s must be true or false, got %v", key, v.Value)
		}
	}
	return nil
}

// yamlFieldNames lists the yaml keys a struct accepts, read from its tags so the list cannot drift away from the type that consumes them.
func yamlFieldNames(v any) map[string]bool {
	out := map[string]bool{}
	t := reflect.TypeOf(v)
	for i := 0; i < t.NumField(); i++ {
		name := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]
		if name == "" || name == "-" {
			name = strings.ToLower(t.Field(i).Name)
		}
		out[name] = true
	}
	return out
}

var (
	configKeys = yamlFieldNames(Config{})
	repoKeys   = yamlFieldNames(Repo{})
	authKeys   = yamlFieldNames(RepoAuth{})
)

// unknownConfigKeys returns the keys in a config document that this build does not read, as paths (repos[0].auth.existingSecret).
func unknownConfigKeys(doc *yaml.Node) []string {
	root := documentMapping(doc)
	if root == nil {
		return nil
	}
	var unknown []string
	add := func(path string) { unknown = append(unknown, path) }
	scanKeys(root, configKeys, "", add)
	if repos := child(root, "repos"); repos != nil && repos.Kind == yaml.SequenceNode {
		for i, item := range repos.Content {
			if item.Kind != yaml.MappingNode {
				continue
			}
			prefix := fmt.Sprintf("repos[%d]", i)
			scanKeys(item, repoKeys, prefix, add)
			if auth := child(item, "auth"); auth != nil && auth.Kind == yaml.MappingNode {
				scanKeys(auth, authKeys, prefix+".auth", add)
			}
		}
	}
	return unknown
}

// documentMapping returns the top-level mapping of a parsed document, or nil.
func documentMapping(doc *yaml.Node) *yaml.Node {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil
	}
	return doc.Content[0]
}

// scanKeys reports every key of a mapping node that known does not contain.
func scanKeys(n *yaml.Node, known map[string]bool, prefix string, add func(string)) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		key := n.Content[i].Value
		if !known[key] {
			if prefix == "" {
				add(key)
			} else {
				add(prefix + "." + key)
			}
		}
	}
}

// child returns the value node for key in a mapping node, or nil.
func child(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
