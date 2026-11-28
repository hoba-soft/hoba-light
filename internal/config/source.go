package config

import (
	"fmt"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"

	"gopkg.in/yaml.v3"
)

// Source is a backup root and its additional exclusion patterns.
type Source struct {
	Encryption *objectcrypto.Profile `yaml:"encryption,omitempty"`
	Path       string                `yaml:"path"`
	Exclude    []string              `yaml:"exclude,omitempty"`
}

func (s *Source) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.ShortTag() != "!!str" {
			return fmt.Errorf("line %d: expected a source path or an object with path and exclude", node.Line)
		}
		*s = Source{Path: node.Value}
	case yaml.MappingNode:
		// Node.Decode does not inherit KnownFields from the config decoder.
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			switch key.Value {
			case "path", "exclude":
			case "encryption":
				profile := node.Content[i+1]
				if profile.Kind == yaml.MappingNode {
					for j := 0; j < len(profile.Content); j += 2 {
						switch profile.Content[j].Value {
						case "salt", "memory_kib", "iterations", "parallelism", "fingerprint":
						default:
							return fmt.Errorf("unknown encryption field %q", profile.Content[j].Value)
						}
					}
				}
			default:
				return fmt.Errorf("line %d: unknown source field %q", key.Line, key.Value)
			}
		}
		type sourceFields Source
		if err := node.Decode((*sourceFields)(s)); err != nil {
			return err
		}
		if s.Encryption != nil {
			return s.Encryption.Validate()
		}
		return nil
	default:
		return fmt.Errorf("line %d: expected a source path or an object with path and exclude", node.Line)
	}
	return nil
}
