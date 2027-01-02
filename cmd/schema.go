package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// schemaDraft is the JSON Schema dialect the schema is written in. The
// YAML language server, used by VS Code and other editors, reads it.
const schemaDraft = "https://json-schema.org/draft/2020-12/schema"

// Rules the schema mirrors. Like validate (see the list in validate.go), the
// schema repeats rules the SDK applies inside pvtr run, and schema_test.go
// checks each one against the SDK's own code:
//
//   - output: validOutputTypes, as config.NewConfig accepts them, in any case
//     and with surrounding spaces;
//   - loglevel: validLogLevels, as hclog.LevelFromString reads them;
//   - concurrency: checkConcurrency, which mirrors command.Run;
//   - ai_provider: the providers ai.NewClientWithAIConfig accepts;
//   - ai_timeout: what time.ParseDuration accepts;
//   - the keys a target and a policy may hold: what config.NewConfig,
//     config.GetServicePlugin and config.GetServiceVersion read.
var aiProviders = []string{"anthropic", "openai"}

// durationPattern matches the form time.ParseDuration accepts: an optional
// sign, then "0" or one or more numbers, each with a unit. A pattern cannot
// see size, so a duration too long for time.Duration (about 292 years)
// matches but is still rejected when pvtr reads it.
const durationPattern = `^[-+]?(0|(([0-9]+(\.[0-9]*)?|\.[0-9]+)(ns|us|µs|μs|ms|s|m|h))+)$`

// concurrencyPattern matches a concurrency given as a string that
// strconv.Atoi reads as a non-negative integer.
const concurrencyPattern = `^(\+?[0-9]+|-0+)$`

func (c *CLI) newConfigSchemaCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "schema",
		Args:  cobra.NoArgs,
		Short: "Print a JSON Schema for the config file, for editor completion and checks.",
		Long: `Print a JSON Schema (draft 2020-12) that describes the pvtr config file: the
keys pvtr run reads, their types, their defaults and the values they accept.
An editor that reads JSON Schema can then complete keys, show what each one
does, and flag a mistyped key or value as you write config.yml.

For VS Code with the YAML extension, save the schema next to the config and
point the config at it on its first line:

  pvtr config schema > pvtr.schema.json
  # yaml-language-server: $schema=./pvtr.schema.json

A target accepts only the keys pvtr reads from it, so a typo such as "plugn"
is flagged. Top-level keys the schema does not describe are allowed, since any
pvtr flag can also be set in the file. The schema checks the file on its own:
PVTR_* environment variables, installed plugins and the policy a target
inherits are for pvtr config validate.`,
		Example:      "  pvtr config schema > pvtr.schema.json",
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeConfigSchema(cmd.OutOrStdout(), c.configSchema())
		},
	}
}

// writeConfigSchema writes the schema as indented JSON.
func writeConfigSchema(w io.Writer, schema map[string]any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(schema)
}

// configFlag returns the pvtr flag a config key is also set by: one on the
// root command, or one of pvtr run's.
func (c *CLI) configFlag(name string) *pflag.Flag {
	if f := c.rootCmd.PersistentFlags().Lookup(name); f != nil {
		return f
	}
	for _, sub := range c.rootCmd.Commands() {
		if sub.Name() == "run" {
			return sub.PersistentFlags().Lookup(name)
		}
	}
	return nil
}

// configSchema builds the schema. Defaults come from pvtr's own flags, so
// the schema shows what pvtr run uses when a key is left out.
func (c *CLI) configSchema() map[string]any {
	def := func(flag string) (string, bool) {
		f := c.configFlag(flag)
		if f == nil {
			return "", false
		}
		return f.DefValue, true
	}
	withDefault := func(schema map[string]any, flag string, convert func(string) any) map[string]any {
		if v, ok := def(flag); ok {
			schema["default"] = convert(v)
		}
		return schema
	}
	asString := func(s string) any { return s }
	asBool := func(s string) any { return s == "true" }
	asInt := func(s string) any {
		var n int
		if _, err := fmt.Sscan(s, &n); err != nil {
			return s
		}
		return n
	}

	properties := map[string]any{
		"targets": map[string]any{
			"description":          "The things a run evaluates, by name. Each target names the plugin that evaluates it and the policy it is evaluated against. Names are matched case-insensitively.",
			"type":                 "object",
			"additionalProperties": map[string]any{"$ref": "#/$defs/target"},
		},
		"services": map[string]any{
			"description":          "Legacy name for targets. Ignored when targets is set.",
			"type":                 "object",
			"deprecated":           true,
			"additionalProperties": map[string]any{"$ref": "#/$defs/target"},
		},
		"target": map[string]any{
			"description": "The one target to run, as with --target. Without it, a run covers every target.",
			"type":        nullable("string"),
		},
		"service": map[string]any{
			"description": "Legacy name for target.",
			"type":        nullable("string"),
			"deprecated":  true,
		},
		"policy": map[string]any{
			"$ref":        "#/$defs/policy",
			"description": "The policy for every target that does not set its own catalogs or applicability.",
		},
		"vars": map[string]any{
			"$ref":        "#/$defs/vars",
			"description": "Plugin settings for every target. A target's own vars win over these; PVTR_VARS_<KEY> wins over both.",
		},
		"loglevel": withDefault(map[string]any{
			"$ref":        "#/$defs/loglevel",
			"description": "How much pvtr and its plugins log. A level hclog does not know falls back to its default.",
		}, "loglevel", asString),
		"output": withDefault(map[string]any{
			"description": "The format plugins write results in.",
			"type":        nullable("string"),
			"anyOf":       anyCase(validOutputTypes, true),
		}, "output", asString),
		"write": withDefault(map[string]any{
			"description": "Write each target's results to the write directory.",
			"type":        "boolean",
		}, "write", asBool),
		"write-directory": withDefault(map[string]any{
			"description": "Where results are written, one folder per target.",
			"type":        nullable("string"),
		}, "write-directory", asString),
		"include-payload": withDefault(map[string]any{
			"description": "Include the raw payload a plugin evaluated in its results. Large; useful for tracing.",
			"type":        "boolean",
		}, "include-payload", asBool),
		"invasive": map[string]any{
			"description": "Let plugins apply changes to a target while evaluating it. A target can turn it on, but not off once it is on here.",
			"type":        "boolean",
			"default":     false,
		},
		"concurrency": withDefault(map[string]any{
			"description": "How many plugins run at once. 0 means one per CPU. Must not be negative.",
			"anyOf": []any{
				map[string]any{"type": "integer", "minimum": 0},
				map[string]any{"type": "string", "pattern": concurrencyPattern},
				map[string]any{"type": "null"},
			},
		}, "concurrency", asInt),
		"hub-url": withDefault(map[string]any{
			"description": "The grc.store hub base URL. The registry host is discovered from it.",
			"type":        "string",
			"format":      "uri",
		}, "hub-url", asString),
		"autoinstall": withDefault(map[string]any{
			"description": "Before a run, install the plugins the config requests that are not installed.",
			"type":        "boolean",
		}, "autoinstall", asBool),
		"binaries-path": map[string]any{
			"description": "Where plugins are installed. Defaults to ~/.privateer/bin.",
			"type":        nullable("string"),
		},
		"benchmark": map[string]any{
			"description": "Time the loader and every step, and write benchmark.json next to the results. Set by pvtr benchmark.",
			"type":        "boolean",
			"default":     false,
		},
		"benchmark-payload-only": map[string]any{
			"description": "With benchmark, time only the loader and skip the steps.",
			"type":        "boolean",
			"default":     false,
		},
	}
	// The ai_* keys may be set at the top level, where every target inherits
	// them, or in vars.
	for key, schema := range aiVarSchemas() {
		properties[key] = schema
	}

	return map[string]any{
		"$schema":              schemaDraft,
		"title":                "pvtr config",
		"description":          "The config file pvtr run reads: --config, else ./config.yml, else ~/.privateer/config.yml.",
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": true,
		"$defs": map[string]any{
			"target":   targetSchema(),
			"policy":   policySchema(),
			"vars":     varsSchema(),
			"loglevel": map[string]any{"type": nullable("string"), "anyOf": anyCase(validLogLevels, false)},
		},
	}
}

// nullable lets a key be null as well as typ. A key left blank in YAML, such
// as "vars:", is null, and for the keys that use this pvtr reads null as
// unset. Booleans do not: a blank "write:" reads as false, so the schema
// flags it.
func nullable(typ string) []string {
	return []string{typ, "null"}
}

// targetSchema describes one target. It holds only the keys pvtr reads from a
// target, so a mistyped key is flagged.
func targetSchema() map[string]any {
	return map[string]any{
		"description": "One thing to evaluate.",
		"type":        "object",
		"required":    []string{"plugin"},
		"properties": map[string]any{
			"plugin": map[string]any{
				"description": "The plugin that evaluates this target, as <namespace>/<plugin_id>.",
				"type":        "string",
				"minLength":   1,
			},
			"version": map[string]any{
				"description": "The plugin version to run. Leave it out for the latest installed version. Quote it: an unquoted 1.10 is the number 1.1.",
				"type":        nullable("string"),
			},
			"policy": map[string]any{
				"$ref":        "#/$defs/policy",
				"description": "This target's policy. Each of catalogs and applicability falls back to the top-level policy when left out.",
			},
			"vars": map[string]any{
				"$ref":        "#/$defs/vars",
				"description": "This target's plugin settings, over the top-level vars.",
			},
			"loglevel": map[string]any{
				"$ref":        "#/$defs/loglevel",
				"description": "This target's log level, over the top-level loglevel.",
			},
			"invasive": map[string]any{
				"description": "Let the plugin apply changes to this target. Cannot turn off a top-level invasive: true.",
				"type":        "boolean",
			},
		},
		"additionalProperties": false,
	}
}

// policySchema describes a policy. A list may also be given as one string,
// which pvtr splits on spaces.
func policySchema() map[string]any {
	list := func(description string) map[string]any {
		return map[string]any{
			"description": description,
			"anyOf": []any{
				map[string]any{"type": "array", "items": map[string]any{"type": "string", "minLength": 1}, "minItems": 1},
				map[string]any{"type": "string", "minLength": 1},
				map[string]any{"type": "null"},
			},
		}
	}
	return map[string]any{
		"type": nullable("object"),
		"properties": map[string]any{
			"catalogs":      list("The catalogs to evaluate, by id."),
			"applicability": list("The applicability groups to evaluate, such as maturity-1. A requirement runs when it applies to one of them."),
		},
		"additionalProperties": false,
	}
}

// varsSchema describes plugin vars. Each plugin defines its own, so any key
// is allowed; the ai_* keys the SDK reads are described.
func varsSchema() map[string]any {
	return map[string]any{
		"type":                 nullable("object"),
		"properties":           aiVarSchemas(),
		"additionalProperties": true,
	}
}

// aiVarSchemas describes the ai_* settings the SDK's AI client reads.
func aiVarSchemas() map[string]any {
	return map[string]any{
		"ai_provider": map[string]any{
			"description": "The AI provider plugins that use AI assistance call.",
			"type":        "string",
			"anyOf":       anyCase(aiProviders, false),
		},
		"ai_model": map[string]any{
			"description": "The provider's model, such as gpt-4o-mini.",
			"type":        "string",
		},
		"ai_api_key": map[string]any{
			"description": "The provider API key. Prefer PVTR_VARS_AI_API_KEY to keep it out of the file.",
			"type":        "string",
		},
		"ai_base_url": map[string]any{
			"description": "A different endpoint for the provider.",
			"type":        "string",
			"format":      "uri",
		},
		"ai_timeout": map[string]any{
			"description": "How long one AI call may take, as a Go duration such as 30s or 1m30s.",
			"type":        "string",
			"pattern":     durationPattern,
		},
		"ai_max_tokens": map[string]any{
			"description": "The most tokens a response may use.",
			"type":        "integer",
			"minimum":     0,
		},
	}
}

// anyCase returns anyOf branches that accept values in any letter case and
// with surrounding spaces, as pvtr reads them. The first branch lists the
// values themselves, which editors offer as completions; the second accepts
// the other spellings. With blank, an empty or blank string is accepted too,
// for a key where that means the default.
func anyCase(values []string, blank bool) []any {
	alternatives := make([]string, 0, len(values))
	for _, v := range values {
		alternatives = append(alternatives, caseInsensitive(v))
	}
	pattern := `^\s*(` + strings.Join(alternatives, "|") + `)\s*$`
	if blank {
		pattern = `^\s*(` + strings.Join(alternatives, "|") + `)?\s*$`
	}
	return []any{
		map[string]any{"enum": values},
		map[string]any{"pattern": pattern},
	}
}

// caseInsensitive turns a word into a pattern that matches it in any case,
// such as "json" into "[jJ][sS][oO][nN]". JSON Schema patterns have no case
// insensitive flag.
func caseInsensitive(word string) string {
	var b strings.Builder
	for _, r := range word {
		upper, lower := unicode.ToUpper(r), unicode.ToLower(r)
		if upper == lower {
			b.WriteString(regexp.QuoteMeta(string(r)))
			continue
		}
		fmt.Fprintf(&b, "[%c%c]", lower, upper)
	}
	return b.String()
}
