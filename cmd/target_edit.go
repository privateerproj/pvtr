package cmd

import (
	"fmt"
	"slices"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

// targetChange is the settings to apply to one target. Empty fields are left
// alone.
type targetChange struct {
	plugin        string
	version       string
	clearVersion  bool
	catalogs      []string
	applicability []string
	vars          []string // key=value
	unsetVars     []string
}

func (c targetChange) empty() bool {
	return c.plugin == "" && c.version == "" && !c.clearVersion && len(c.catalogs) == 0 &&
		len(c.applicability) == 0 && len(c.vars) == 0 && len(c.unsetVars) == 0
}

// validate checks the change on its own, before any file is read.
func (c targetChange) validate() error {
	if strings.Contains(c.plugin, "@") {
		return fmt.Errorf("put the version in --version, not in --plugin")
	}
	if c.version != "" && c.clearVersion {
		return fmt.Errorf("give --version or --clear-version, not both")
	}
	for _, pair := range c.vars {
		key, _, ok := strings.Cut(pair, "=")
		if !ok || strings.TrimSpace(key) == "" {
			// The value may be a secret, so it is not repeated.
			return fmt.Errorf("--var must be key=value")
		}
		if slices.ContainsFunc(c.unsetVars, func(u string) bool { return strings.EqualFold(u, key) }) {
			return fmt.Errorf("var %q is both set and unset", key)
		}
	}
	return nil
}

// apply makes the change to a target's mapping.
func (c targetChange) apply(target *yaml.Node) error {
	if c.plugin != "" {
		setKey(target, "plugin", scalarNode(c.plugin))
	}
	if c.version != "" {
		setKey(target, "version", scalarNode(c.version))
	}
	if c.clearVersion {
		deleteKey(target, "version")
	}
	if len(c.catalogs) > 0 || len(c.applicability) > 0 {
		policy, err := childMapping(target, "policy")
		if err != nil {
			return err
		}
		if len(c.catalogs) > 0 {
			setKey(policy, "catalogs", flowList(c.catalogs))
		}
		if len(c.applicability) > 0 {
			setKey(policy, "applicability", flowList(c.applicability))
		}
	}
	if len(c.vars) == 0 && len(c.unsetVars) == 0 {
		return nil
	}
	vars, err := childMapping(target, "vars")
	if err != nil {
		return err
	}
	for _, pair := range c.vars {
		key, value, _ := strings.Cut(pair, "=")
		setKey(vars, key, varNode(value))
	}
	for _, key := range c.unsetVars {
		if !deleteKey(vars, key) {
			return fmt.Errorf("the target has no var %q", key)
		}
	}
	return nil
}

func flowList(values []string) *yaml.Node {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
	for _, v := range values {
		seq.Content = append(seq.Content, scalarNode(v))
	}
	return seq
}

// varNode keeps "true", "false" and whole numbers typed, because plugins read
// them with GetBool and GetInt, which return nothing for a string.
func varNode(value string) *yaml.Node {
	var parsed yaml.Node
	if err := yaml.Unmarshal([]byte(value), &parsed); err == nil && len(parsed.Content) == 1 {
		node := parsed.Content[0]
		canonical := node.Tag == "!!bool" && (value == "true" || value == "false") ||
			node.Tag == "!!int" && isPlainInt(value)
		if canonical {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: node.Tag, Value: value}
		}
	}
	return scalarNode(value)
}

// isPlainInt accepts decimal integers without a sign or leading zero, so that
// an ID such as "007" stays a string.
func isPlainInt(value string) bool {
	if value == "" || (len(value) > 1 && value[0] == '0') || len(value) > 15 {
		return false
	}
	return strings.Trim(value, "0123456789") == ""
}

// cloneNode copies a subtree. Anchors are dropped: a second definition of one
// would change what existing aliases mean.
func cloneNode(node *yaml.Node) *yaml.Node {
	if node == nil {
		return nil
	}
	clone := *node
	clone.Anchor = ""
	clone.Content = nil
	for _, child := range node.Content {
		clone.Content = append(clone.Content, cloneNode(child))
	}
	return &clone
}

// addTarget appends a new target. A plugin is required, since a target without
// one cannot run.
func addTarget(doc *configDoc, name string, change targetChange) error {
	if change.plugin == "" {
		return fmt.Errorf("a new target needs a plugin: pass --plugin or --interactive")
	}
	targets, err := doc.targets()
	if err != nil {
		return err
	}
	if err := newTargetName(targets, name); err != nil {
		return err
	}
	target := mappingNode()
	if err := change.apply(target); err != nil {
		return err
	}
	setKey(targets, name, target)
	return nil
}

func removeTarget(doc *configDoc, name string) error {
	if _, _, err := doc.target(name); err != nil {
		return err
	}
	targets, err := doc.targets()
	if err != nil {
		return err
	}
	deleteKey(targets, name)
	// A default target that no longer exists would break the next run.
	root := doc.root.Content[0]
	for _, key := range []string{"target", "service"} {
		if value, _ := lookup(root, key); value != nil && strings.EqualFold(value.Value, name) {
			deleteKey(root, key)
		}
	}
	return nil
}

func renameTarget(doc *configDoc, from, to string) error {
	_, written, err := doc.target(from)
	if err != nil {
		return err
	}
	targets, err := doc.targets()
	if err != nil {
		return err
	}
	// Changing only the case is allowed; viper treats both as one name.
	if !strings.EqualFold(written, to) {
		if err := newTargetName(targets, to); err != nil {
			return err
		}
	} else if !validTargetName.MatchString(to) {
		return fmt.Errorf("invalid target name %q", to)
	}
	_, i := lookup(targets, from)
	targets.Content[i].Value = to
	root := doc.root.Content[0]
	for _, key := range []string{"target", "service"} {
		if value, _ := lookup(root, key); value != nil && strings.EqualFold(value.Value, from) {
			value.Value = to
		}
	}
	return nil
}

func copyTarget(doc *configDoc, from, to string, change targetChange) error {
	source, _, err := doc.target(from)
	if err != nil {
		return err
	}
	targets, err := doc.targets()
	if err != nil {
		return err
	}
	if err := newTargetName(targets, to); err != nil {
		return err
	}
	clone := cloneNode(source)
	if err := change.apply(clone); err != nil {
		return err
	}
	setKey(targets, to, clone)
	return nil
}
