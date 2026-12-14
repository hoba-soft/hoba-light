package model

import (
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"
)

type Retention struct {
	TrashDays int `yaml:"trash_days,omitempty"`
	Days      int `yaml:"days,omitempty"`
	Sessions  int `yaml:"sessions,omitempty"`
}

func (r Retention) Enabled() bool { return r.Days > 0 || r.Sessions > 0 }
func (r Retention) Validate() error {
	if r.Days < 0 || r.Days > 365000 || r.Sessions < 0 {
		return errors.New("retention.days must be between 0 and 365000; retention.sessions must be nonnegative")
	}
	return nil
}

func (r *Retention) UnmarshalYAML(node *yaml.Node) error {
	if node.Tag == "!!null" {
		*r = Retention{}
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return errors.New("retention must be a mapping of days, sessions and trash_days")
	}
	var decoded Retention
	seen := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		if key != "days" && key != "sessions" && key != "trash_days" {
			return fmt.Errorf("unknown retention option %q", key)
		}
		if seen[key] {
			return fmt.Errorf("duplicate retention option %q", key)
		}
		seen[key] = true
		if value.Tag != "!!int" {
			return fmt.Errorf("retention.%s must be a nonnegative integer", key)
		}
		var count int
		if err := value.Decode(&count); err != nil {
			return err
		}
		switch key {
		case "days":
			decoded.Days = count
		case "sessions":
			decoded.Sessions = count
		case "trash_days":
			if count < 1 || count > 365000 {
				return errors.New("retention.trash_days must be between 1 and 365000")
			}
			decoded.TrashDays = count
		}
	}
	if err := decoded.Validate(); err != nil {
		return err
	}
	*r = decoded
	return nil
}
