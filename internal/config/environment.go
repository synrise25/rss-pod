package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

func resolveEnvironment(root *yaml.Node) error {
	// Defer substitution until aliases have been checked. An optional Telegram
	// setting can also be referenced by a service that requires the variable.
	type scope uint8
	const (
		required scope = iota
		document
		notifications
		telegram
		optional
	)
	type aliasVisit struct {
		target *yaml.Node
		scope  scope
	}
	values := make(map[*yaml.Node]string)
	checkedAliases := make(map[aliasVisit]bool)
	var visit func(*yaml.Node, scope) error
	visit = func(node *yaml.Node, parent scope) error {
		if node.Kind == yaml.AliasNode {
			key := aliasVisit{node.Alias, parent}
			if checkedAliases[key] {
				return nil
			}
			checkedAliases[key] = true
			node = node.Alias
		}
		if node.Kind == yaml.ScalarNode && node.Tag == "!!str" && strings.HasPrefix(node.Value, "env://") {
			name := strings.TrimPrefix(node.Value, "env://")
			if name == "" {
				return errors.New("invalid empty env reference")
			}
			value, ok := os.LookupEnv(name)
			if !ok && parent != optional {
				return fmt.Errorf("environment variable %s is not set", name)
			}
			values[node] = value
		}
		for i, child := range node.Content {
			field := parent
			if node.Kind == yaml.MappingNode && i%2 == 1 {
				key := node.Content[i-1]
				switch {
				case key.Tag == "!!merge":
					// Merged keys belong to the containing mapping.
				case parent == document && key.Value == "notifications":
					field = notifications
				case parent == notifications && key.Value == "telegram":
					field = telegram
				case parent == telegram && (key.Value == "bot_token" || key.Value == "chat_id" || key.Value == "proxy"):
					field = optional
				default:
					field = required
				}
			}
			if err := visit(child, field); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(root, document); err != nil {
		return err
	}
	for node, value := range values {
		node.Value = value
	}
	return nil
}
