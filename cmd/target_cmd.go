package cmd

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/privateerproj/privateer-sdk/config"
	"github.com/spf13/cobra"
	yaml "go.yaml.in/yaml/v3"
)

// targetRow is one target as `config target list` shows it.
type targetRow struct {
	Name          string   `json:"name"`
	Plugin        string   `json:"plugin"`
	Version       string   `json:"version,omitempty"`
	Catalogs      []string `json:"catalogs,omitempty"`
	Applicability []string `json:"applicability,omitempty"`
	Default       bool     `json:"default,omitempty"`
}

func targetCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "target",
		Short: "List, add and change the targets in the config.",
		Long: `List, add and change the targets in the config file.

Edits keep the comments and order of the rest of the file. Blank lines and
unusual indentation may be normalized. Preview any edit with --dry-run.`,
		Args: cobra.NoArgs,
	}
	cmd.AddCommand(targetListCmd(), targetShowCmd(), targetAddCmd(), targetSetCmd(),
		targetRemoveCmd(), targetRenameCmd(), targetCopyCmd())
	return cmd
}

// openCurrentConfig opens the config pvtr run would read.
func openCurrentConfig() (*configDoc, error) {
	path, err := editableConfigPath()
	if err != nil {
		return nil, err
	}
	return openConfigDoc(path)
}

// editConfig applies edit to the config and writes it, or prints the diff.
func editConfig(cmd *cobra.Command, done string, edit func(*configDoc) error) error {
	doc, err := openCurrentConfig()
	if err != nil {
		return err
	}
	// The diff is against the file re-encoded without the edit, so it shows
	// only this change and not the encoder's normalizing.
	before, err := doc.encode()
	if err != nil {
		return err
	}
	if err := edit(doc); err != nil {
		return err
	}
	after, err := doc.encode()
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if dryRun, _ := cmd.Flags().GetBool("dry-run"); dryRun {
		_, err := fmt.Fprintf(out, "%s%s was not changed (--dry-run)\n", renderDiff(string(before), string(after)), doc.path)
		return err
	}
	if err := doc.save(after); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s in %s\nCheck it with: pvtr config validate\n", done, doc.path)
	return err
}

func addChangeFlags(cmd *cobra.Command, change *targetChange) {
	flags := cmd.Flags()
	flags.StringVarP(&change.plugin, "plugin", "p", "", "Plugin, as <namespace>/<plugin_id>")
	flags.StringVar(&change.version, "version", "", "Plugin version to pin")
	flags.StringSliceVar(&change.catalogs, "catalog", nil, "Control catalog (repeatable; replaces the list)")
	flags.StringSliceVar(&change.applicability, "applicability", nil, "Applicability (repeatable; replaces the list)")
	flags.StringArrayVar(&change.vars, "var", nil, "Plugin var as key=value (repeatable)")
	flags.Bool("dry-run", false, "Show the change without writing it")
}

func targetListCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "list",
		Args:         cobra.NoArgs,
		Short:        "List the targets in the config.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			doc, err := openCurrentConfig()
			if err != nil {
				return err
			}
			rows, err := targetRows(doc)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
				return encodeIndented(out, rows)
			}
			return writeTargetTable(out, doc.path, rows)
		},
	}
	cmd.Flags().Bool("json", false, "Print the targets as JSON")
	return cmd
}

// targetRows reads what each target sets, falling back to the top-level policy
// as the SDK does.
func targetRows(doc *configDoc) ([]targetRow, error) {
	var settings struct {
		Target  string `yaml:"target"`
		Service string `yaml:"service"`
		Policy  struct {
			Catalogs      []string `yaml:"catalogs"`
			Applicability []string `yaml:"applicability"`
		} `yaml:"policy"`
	}
	if err := doc.root.Decode(&settings); err != nil {
		return nil, fmt.Errorf("reading %s: %w", doc.path, err)
	}
	targets, err := doc.targets()
	if err != nil {
		return nil, err
	}
	chosen := settings.Target
	if chosen == "" {
		chosen = settings.Service
	}
	rows := []targetRow{}
	for _, name := range targetKeys(targets) {
		var target struct {
			Plugin  string `yaml:"plugin"`
			Version string `yaml:"version"`
			Policy  struct {
				Catalogs      []string `yaml:"catalogs"`
				Applicability []string `yaml:"applicability"`
			} `yaml:"policy"`
		}
		node, _ := lookup(targets, name)
		if err := node.Decode(&target); err != nil {
			return nil, fmt.Errorf("target %q: %w", name, err)
		}
		row := targetRow{
			Name: name, Plugin: target.Plugin, Version: target.Version,
			Catalogs: target.Policy.Catalogs, Applicability: target.Policy.Applicability,
			Default: strings.EqualFold(name, chosen),
		}
		if len(row.Catalogs) == 0 {
			row.Catalogs = settings.Policy.Catalogs
		}
		if len(row.Applicability) == 0 {
			row.Applicability = settings.Policy.Applicability
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func writeTargetTable(out io.Writer, path string, rows []targetRow) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintf(out, "No targets in %s; add one with: pvtr config target add --interactive\n", path)
		return err
	}
	table := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(table, "NAME\tPLUGIN\tVERSION\tCATALOGS\tAPPLICABILITY")
	for _, row := range rows {
		name := row.Name
		if row.Default {
			name += " (default)"
		}
		version := row.Version
		if version == "" {
			version = "latest"
		}
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", printableText(name), printableText(row.Plugin),
			printableText(version), printableText(strings.Join(row.Catalogs, ",")), printableText(strings.Join(row.Applicability, ",")))
	}
	return table.Flush()
}

func targetShowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "show <name>",
		Args:         cobra.ExactArgs(1),
		Short:        "Print one target as written, with secrets masked.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			doc, err := openCurrentConfig()
			if err != nil {
				return err
			}
			node, name, err := doc.target(args[0])
			if err != nil {
				return err
			}
			shown := cloneNode(node)
			if reveal, _ := cmd.Flags().GetBool("show-secrets"); !reveal {
				maskNode(shown)
			}
			wrapper := mappingNode()
			addPair(wrapper, scalarNode(name), shown)
			data, err := yaml.Marshal(wrapper)
			if err != nil {
				return fmt.Errorf("encoding target: %w", err)
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	cmd.Flags().Bool("show-secrets", false, "Print values of vars that look like credentials")
	return cmd
}

// maskNode hides, in a copy, every value under a key that names a credential.
// It works on the tree, so multi-line and quoted values are covered.
func maskNode(node *yaml.Node) {
	if node.Kind != yaml.MappingNode {
		for _, child := range node.Content {
			maskNode(child)
		}
		return
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if secretName(node.Content[i].Value) {
			node.Content[i+1] = scalarNode("********")
			continue
		}
		maskNode(node.Content[i+1])
	}
}

func targetAddCmd() *cobra.Command {
	var change targetChange
	cmd := &cobra.Command{
		Use:   "add [name]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Add a target.",
		Long: `Add a target to the config. With --interactive, pvtr asks for whatever the
flags leave out, and offers the installed plugins.

A value passed with --var lands in your shell history. For tokens, prefer
--interactive or a PVTR_VARS_<KEY> environment variable.`,
		Example: `  pvtr config target add --interactive
  pvtr config target add api --plugin openssf/github-repo \
    --catalog osps-baseline --applicability maturity-1 --var repo=api`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := change.validate(); err != nil {
				return err
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			if interactive, _ := cmd.Flags().GetBool("interactive"); interactive {
				doc, err := openCurrentConfig()
				if err != nil {
					return err
				}
				targets, err := doc.targets()
				if err != nil {
					return err
				}
				installed, err := installedNames()
				if err != nil {
					return err
				}
				// Prompts go to stderr, so --dry-run output stays clean.
				prompts := newPrompter(cmd.InOrStdin(), cmd.ErrOrStderr())
				name, change, err = promptTarget(prompts, name, change, installed, func(n string) error {
					return newTargetName(targets, n)
				})
				if err != nil {
					return err
				}
				if err := change.validate(); err != nil {
					return err
				}
			}
			if name == "" {
				return fmt.Errorf("give the target a name, or pass --interactive")
			}
			return editConfig(cmd, "Added target "+name, func(doc *configDoc) error {
				return addTarget(doc, name, change)
			})
		},
	}
	addChangeFlags(cmd, &change)
	cmd.Flags().BoolP("interactive", "i", false, "Ask for anything not given as a flag")
	return cmd
}

// installedNames lists the installed plugins' names, once each.
func installedNames() ([]string, error) {
	manifest, err := loadManifestPlugins(config.GetBinariesPath())
	if err != nil {
		return nil, fmt.Errorf("reading installed plugins: %w", err)
	}
	var names []string
	for _, plugin := range manifest {
		names = append(names, plugin.Name)
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

func targetSetCmd() *cobra.Command {
	var change targetChange
	cmd := &cobra.Command{
		Use:   "set <name>",
		Args:  cobra.ExactArgs(1),
		Short: "Change a target's plugin, version, policy or vars.",
		Example: `  pvtr config target set api --version 0.33.2
  pvtr config target set api --clear-version --var branch=main --unset-var debug`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if change.empty() {
				return fmt.Errorf("nothing to change; see pvtr config target set --help")
			}
			if err := change.validate(); err != nil {
				return err
			}
			return editConfig(cmd, "Updated target "+args[0], func(doc *configDoc) error {
				node, _, err := doc.target(args[0])
				if err != nil {
					return err
				}
				return change.apply(node)
			})
		},
	}
	addChangeFlags(cmd, &change)
	cmd.Flags().BoolVar(&change.clearVersion, "clear-version", false, "Remove the version pin")
	cmd.Flags().StringSliceVar(&change.unsetVars, "unset-var", nil, "Var to remove (repeatable)")
	return cmd
}

func targetRemoveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "remove <name>",
		Args:         cobra.ExactArgs(1),
		Short:        "Remove a target.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return editConfig(cmd, "Removed target "+args[0], func(doc *configDoc) error {
				return removeTarget(doc, args[0])
			})
		},
	}
	cmd.Flags().Bool("dry-run", false, "Show the change without writing it")
	return cmd
}

func targetRenameCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:          "rename <old> <new>",
		Args:         cobra.ExactArgs(2),
		Short:        "Rename a target.",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return editConfig(cmd, "Renamed target "+args[0]+" to "+args[1], func(doc *configDoc) error {
				return renameTarget(doc, args[0], args[1])
			})
		},
	}
	cmd.Flags().Bool("dry-run", false, "Show the change without writing it")
	return cmd
}

func targetCopyCmd() *cobra.Command {
	var change targetChange
	cmd := &cobra.Command{
		Use:          "copy <from> <to>",
		Args:         cobra.ExactArgs(2),
		Short:        "Copy a target, optionally changing settings.",
		Example:      `  pvtr config target copy api web --var repo=web`,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := change.validate(); err != nil {
				return err
			}
			return editConfig(cmd, "Copied target "+args[0]+" to "+args[1], func(doc *configDoc) error {
				return copyTarget(doc, args[0], args[1], change)
			})
		},
	}
	addChangeFlags(cmd, &change)
	return cmd
}
