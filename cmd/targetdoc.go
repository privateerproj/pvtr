package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/privateerproj/privateer-sdk/utils"
	"github.com/spf13/viper"
	yaml "go.yaml.in/yaml/v3"
)

// configDoc is a config file held as a YAML tree, so that editing one target
// leaves the comments, order and quoting of everything else as they were.
type configDoc struct {
	path     string
	original []byte
	mode     fs.FileMode
	root     yaml.Node
}

// targetName accepts names viper can address: it splits keys on dots, and a
// name with spaces or slashes cannot name a results directory.
var validTargetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// editableConfigPath is the config pvtr run would read: --config, else
// ./config.yml, else ~/.privateer/config.yml.
func editableConfigPath() (string, error) {
	if path := viper.GetString("config"); path != "" {
		return path, nil
	}
	candidates := []string{"config.yml"}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(home, ".privateer", "config.yml"))
	}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return path, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("reading config: %w", err)
		}
	}
	return "", errors.New("no config file found: create one with pvtr init, or pass --config")
}

// openConfigDoc reads path for editing. Only YAML is edited: writing JSON back
// through a YAML encoder would change its format.
func openConfigDoc(path string) (*configDoc, error) {
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".yml" && ext != ".yaml" {
		return nil, fmt.Errorf("%s: only .yml and .yaml configs can be edited", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config: %w", err)
	}
	doc := &configDoc{path: path, original: data, mode: info.Mode().Perm()}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&doc.root); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s holds more than one YAML document; only the first would be kept", path)
	}
	if doc.root.Kind == 0 {
		doc.root = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mappingNode()}}
	}
	if doc.root.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: the config must be a mapping", path)
	}
	return doc, nil
}

// lookup returns the value of key in mapping and the index of the key, matching
// case-insensitively as viper does. The index is -1 when it is absent.
func lookup(mapping *yaml.Node, key string) (*yaml.Node, int) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil, -1
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if strings.EqualFold(mapping.Content[i].Value, key) {
			return mapping.Content[i+1], i
		}
	}
	return nil, -1
}

// setKey replaces key's value, or appends the pair, keeping the old value's
// comments.
func setKey(mapping *yaml.Node, key string, value *yaml.Node) {
	if old, i := lookup(mapping, key); i >= 0 {
		value.HeadComment, value.LineComment, value.FootComment = old.HeadComment, old.LineComment, old.FootComment
		mapping.Content[i+1] = value
		return
	}
	// "{}" would otherwise keep new keys on one line.
	if len(mapping.Content) == 0 {
		mapping.Style = 0
	}
	addPair(mapping, scalarNode(key), value)
}

func deleteKey(mapping *yaml.Node, key string) bool {
	_, i := lookup(mapping, key)
	if i < 0 {
		return false
	}
	mapping.Content = slices.Delete(mapping.Content, i, i+2)
	return true
}

// childMapping returns the mapping under key, creating it when it is absent or
// empty ("vars:" with no value).
func childMapping(parent *yaml.Node, key string) (*yaml.Node, error) {
	child, _ := lookup(parent, key)
	switch {
	case child == nil, child.Kind == yaml.ScalarNode && child.Tag == "!!null":
		child = mappingNode()
		setKey(parent, key, child)
	case child.Kind != yaml.MappingNode:
		return nil, fmt.Errorf("%q is not a mapping; edit it by hand", key)
	}
	return child, nil
}

// targets returns the mapping that holds the targets: "targets", else the
// legacy "services" when that is the only one, as the SDK reads them.
func (d *configDoc) targets() (*yaml.Node, error) {
	root := d.root.Content[0]
	key := "targets"
	if _, i := lookup(root, key); i < 0 {
		if _, legacy := lookup(root, "services"); legacy >= 0 {
			key = "services"
		}
	}
	return childMapping(root, key)
}

// target returns the named target's mapping and its name as written.
func (d *configDoc) target(name string) (*yaml.Node, string, error) {
	targets, err := d.targets()
	if err != nil {
		return nil, "", err
	}
	node, i := lookup(targets, name)
	if i < 0 {
		have := targetKeys(targets)
		if len(have) == 0 {
			return nil, "", fmt.Errorf("no target %q: %s has no targets", name, d.path)
		}
		return nil, "", fmt.Errorf("no target %q in %s; it has: %s", name, d.path, strings.Join(have, ", "))
	}
	// An alias shares its anchor's content, so editing it would edit both.
	if node.Kind != yaml.MappingNode {
		return nil, "", fmt.Errorf("target %q is not a mapping of its own; edit it by hand", name)
	}
	return node, targets.Content[i].Value, nil
}

func targetKeys(targets *yaml.Node) []string {
	var names []string
	for i := 0; i+1 < len(targets.Content); i += 2 {
		names = append(names, targets.Content[i].Value)
	}
	return names
}

// newTargetName checks name can be added.
func newTargetName(targets *yaml.Node, name string) error {
	if !validTargetName.MatchString(name) {
		return fmt.Errorf("invalid target name %q: use letters, digits, - and _", name)
	}
	if _, i := lookup(targets, name); i >= 0 {
		return fmt.Errorf("target %q already exists", targets.Content[i].Value)
	}
	return nil
}

// encode renders the tree and checks the result still loads, since removing a
// node that defines an anchor would break the aliases to it.
func (d *configDoc) encode() ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(&d.root); err != nil {
		return nil, fmt.Errorf("encoding config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encoding config: %w", err)
	}
	var check map[string]any
	if err := yaml.Unmarshal(buf.Bytes(), &check); err != nil {
		return nil, fmt.Errorf("this change would leave the config unreadable (%w); edit it by hand", err)
	}
	return buf.Bytes(), nil
}

// save writes the config atomically, keeping its permissions.
func (d *configDoc) save(data []byte) error {
	// Replacing a symlink would leave the file it points to unchanged.
	path, err := filepath.EvalSymlinks(d.path)
	if err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	if err := utils.WriteFileAtomic(path, data, d.mode); err != nil {
		return fmt.Errorf("writing config: %w", err)
	}
	return nil
}
