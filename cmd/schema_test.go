package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	hclog "github.com/hashicorp/go-hclog"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/spf13/viper"
	"go.yaml.in/yaml/v3"

	"github.com/privateerproj/privateer-sdk/ai"
	"github.com/privateerproj/privateer-sdk/ai/provider"
	"github.com/privateerproj/privateer-sdk/command/harness"
	"github.com/privateerproj/privateer-sdk/config"
)

// compiledSchema compiles the schema the CLI prints. Compiling checks it
// against the draft 2020-12 metaschema; formats such as uri are asserted.
func compiledSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	var buf bytes.Buffer
	if err := writeConfigSchema(&buf, schemaCLI().configSchema()); err != nil {
		t.Fatal(err)
	}
	doc, err := jsonschema.UnmarshalJSON(&buf)
	if err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	// An absolute URI, so the compiler does not look for a file.
	const uri = "urn:pvtr:config-schema"
	if err := compiler.AddResource(uri, doc); err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile(uri)
	if err != nil {
		t.Fatalf("schema does not compile: %v", err)
	}
	return schema
}

// checkYAML validates a config written as YAML against the schema and
// returns the validation error, if any. The YAML is turned into JSON first,
// as an editor's YAML language server does.
func checkYAML(t *testing.T, schema *jsonschema.Schema, doc string) error {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
		t.Fatalf("bad YAML in test: %v\n%s", err, doc)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("YAML does not convert to JSON: %v", err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return schema.Validate(inst)
}

// schemaCLI is the real CLI. The schema reads its defaults from pvtr's root
// flags, which a test CLI does not register.
func schemaCLI() *CLI {
	return NewCLI("1.0.0", "hash", "date")
}

func TestConfigSchema_CompilesAgainstTheMetaschema(t *testing.T) {
	schema := compiledSchema(t)
	if schema.DraftVersion != 2020 {
		t.Errorf("draft = %d, want 2020-12", schema.DraftVersion)
	}
}

func TestConfigSchemaCmd(t *testing.T) {
	var out bytes.Buffer
	c := schemaCLI()
	c.rootCmd.SetOut(&out)
	c.rootCmd.SetErr(&out)
	c.rootCmd.SetArgs([]string{"config", "schema"})
	if code := c.execute(); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out.String())
	}
	var printed map[string]any
	if err := json.Unmarshal(out.Bytes(), &printed); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out.String())
	}
	if printed["$schema"] != schemaDraft || printed["title"] != "pvtr config" {
		t.Errorf("$schema = %v, title = %v", printed["$schema"], printed["title"])
	}
	if !strings.HasSuffix(out.String(), "}\n") {
		t.Errorf("output does not end in a newline")
	}

	t.Run("the same every time", func(t *testing.T) {
		var again bytes.Buffer
		c2 := schemaCLI()
		c2.rootCmd.SetOut(&again)
		c2.rootCmd.SetArgs([]string{"config", "schema"})
		c2.execute()
		if again.String() != out.String() {
			t.Errorf("two runs printed different schemas")
		}
	})
	t.Run("no arguments", func(t *testing.T) {
		var buf bytes.Buffer
		c3 := schemaCLI()
		c3.rootCmd.SetOut(&buf)
		c3.rootCmd.SetErr(&buf)
		c3.rootCmd.SetArgs([]string{"config", "schema", "extra"})
		if code := c3.execute(); code == 0 || !strings.Contains(buf.String(), "unknown command") && !strings.Contains(buf.String(), "accepts 0 arg") {
			t.Errorf("exit %d for an extra argument:\n%s", code, buf.String())
		}
	})
}

// The defaults in the schema are the defaults of pvtr's flags.
func TestConfigSchema_DefaultsAreTheFlagDefaults(t *testing.T) {
	c := schemaCLI()
	props := c.configSchema()["properties"].(map[string]any)
	for key, want := range map[string]any{
		"loglevel":        "error",
		"output":          "yaml",
		"write":           true,
		"write-directory": "evaluation_results",
		"include-payload": false,
		"concurrency":     1,
		"autoinstall":     false,
	} {
		got := props[key].(map[string]any)["default"]
		if got != want {
			t.Errorf("%s default = %#v, want %#v", key, got, want)
		}
		flag := c.configFlag(key)
		if flag == nil {
			t.Errorf("pvtr has no --%s flag", key)
			continue
		}
		if flagDefault := strings.ToLower(flag.DefValue); flagDefault != strings.ToLower(toString(want)) {
			t.Errorf("--%s defaults to %q, the schema says %v", key, flag.DefValue, want)
		}
	}
	hub := props["hub-url"].(map[string]any)["default"]
	if flag := c.configFlag("hub-url"); flag == nil || hub != flag.DefValue || hub == "" {
		t.Errorf("hub-url default = %v", hub)
	}
}

func toString(v any) string {
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}

func TestConfigSchema_AcceptsValidConfigs(t *testing.T) {
	schema := compiledSchema(t)
	for name, doc := range map[string]string{
		"minimal": `
targets:
  my-repo:
    plugin: openssf/github-repo
    policy:
      catalogs: [osps-baseline]
      applicability: [maturity-1]
`,
		"everything": `
target: my-repo
loglevel: Debug
output: " JSON "
write: true
write-directory: results
include-payload: false
invasive: false
concurrency: 4
hub-url: https://hub.example.com
autoinstall: true
binaries-path: ./.privateer/bin
benchmark: false
benchmark-payload-only: false
ai_provider: OpenAI
ai_model: gpt-4o-mini
ai_timeout: 1m30s
ai_max_tokens: 2048
policy:
  catalogs: [osps-baseline]
  applicability: [maturity-1]
vars:
  owner: acme
  retries: 3
  nested: {a: [1, 2]}
targets:
  my-repo:
    plugin: openssf/github-repo
    version: "1.4.0"
    loglevel: off
    invasive: true
    vars:
      repo: widgets
      ai_api_key: "<from env>"
    policy:
      applicability: maturity-2
  other:
    plugin: acme/scanner
`,
		"legacy services": `
service: svc
services:
  svc:
    plugin: acme/scanner
`,
		"an extra top-level key, as any flag may be": `
silent: true
targets:
  t: {plugin: acme/scanner}
`,
		"concurrency as a string": `
concurrency: "0"
targets:
  t: {plugin: acme/scanner}
`,
		"empty output means the default": `
output: ""
targets:
  t: {plugin: acme/scanner}
`,
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkYAML(t, schema, doc); err != nil {
				t.Errorf("valid config rejected: %v", err)
			}
		})
	}
}

// A key left blank in YAML is null. For these keys pvtr reads null as unset,
// so the schema accepts it; for a boolean, null reads as false, so the schema
// flags it. Each case checks what the SDK makes of the null.
func TestSDKMirror_SchemaBlankKeys(t *testing.T) {
	schema := compiledSchema(t)
	const base = "  svc:\n    plugin: a/b\n"
	read := func(doc string) config.Config {
		viper.Reset()
		viper.SetConfigType("yaml")
		if err := viper.ReadConfig(strings.NewReader(doc)); err != nil {
			t.Fatal(err)
		}
		viper.Set("service", "svc")
		return config.NewConfig(nil)
	}
	t.Cleanup(viper.Reset)
	for _, tc := range []struct {
		name, doc string
		unset     func(c config.Config) bool
	}{
		{"output", "output:\npolicy: {catalogs: [c], applicability: [x]}\ntargets:\n" + base, func(c config.Config) bool { return c.Output == "yaml" }},
		{"loglevel", "loglevel:\npolicy: {catalogs: [c], applicability: [x]}\ntargets:\n" + base, func(c config.Config) bool { return strings.EqualFold(c.LogLevel, "error") }},
		{"write-directory", "write-directory:\npolicy: {catalogs: [c], applicability: [x]}\ntargets:\n" + base, func(c config.Config) bool { return c.WriteDirectory != "" }},
		{"vars", "vars:\npolicy: {catalogs: [c], applicability: [x]}\ntargets:\n" + base, func(c config.Config) bool { return len(c.Vars) == 0 && c.Error == nil }},
		{"policy", "policy:\ntargets:\n  svc:\n    plugin: a/b\n    policy: {catalogs: [c], applicability: [x]}\n", func(c config.Config) bool { return c.Error == nil }},
		{"target vars, loglevel, version and policy", "policy: {catalogs: [c], applicability: [x]}\ntargets:\n" + base + "    vars:\n    loglevel:\n    version:\n    policy:\n",
			func(c config.Config) bool {
				return c.Error == nil && len(c.Vars) == 0 && config.GetServiceVersion("svc") == "" && c.Policy.ControlCatalogs[0] == "c"
			}},
		{"policy lists", "policy: {catalogs: [c], applicability: [x]}\ntargets:\n" + base + "    policy:\n      catalogs:\n      applicability:\n",
			func(c config.Config) bool {
				return c.Error == nil && c.Policy.ControlCatalogs[0] == "c" && c.Policy.Applicability[0] == "x"
			}},
		{"concurrency", "concurrency:\ntargets:\n" + base, func(config.Config) bool {
			var r validationReport
			checkConcurrency(&r)
			return len(r.Findings) == 0
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.unset(read(tc.doc)) {
				t.Errorf("pvtr does not read the blank %s as unset", tc.name)
			}
			if err := checkYAML(t, schema, tc.doc); err != nil {
				t.Errorf("schema rejects the blank %s: %v", tc.name, err)
			}
		})
	}

	t.Run("a blank boolean reads as false", func(t *testing.T) {
		doc := "write:\npolicy: {catalogs: [c], applicability: [x]}\ntargets:\n" + base
		viper.Reset()
		if c := read(doc); c.Write {
			t.Errorf("a blank write reads as true")
		}
		if err := checkYAML(t, schema, doc); err == nil {
			t.Errorf("schema accepts a blank write, which turns writing off")
		}
	})
}

func TestConfigSchema_RejectsMistakes(t *testing.T) {
	schema := compiledSchema(t)
	for name, doc := range map[string]string{
		"a mistyped target key":             "targets:\n  t: {plugn: acme/scanner}\n",
		"a mistyped key next to the plugin": "targets:\n  t: {plugin: acme/scanner, polcy: {catalogs: [c]}}\n",
		"a target without a plugin":         "targets:\n  t: {policy: {catalogs: [c]}}\n",
		"an empty plugin":                   "targets:\n  t: {plugin: \"\"}\n",
		"a target that is not a map":        "targets:\n  t: acme/scanner\n",
		"an unquoted version":               "targets:\n  t: {plugin: a/b, version: 1.10}\n",
		"a mistyped policy key":             "targets:\n  t: {plugin: a/b, policy: {catalog: [c]}}\n",
		"an empty catalogs list":            "policy: {catalogs: []}\n",
		"a catalog that is a number":        "policy: {catalogs: [1]}\n",
		"vars that are a list":              "vars: [a, b]\n",
		"target vars that are a list":       "targets:\n  t: {plugin: a/b, vars: [a]}\n",
		"an unknown output":                 "output: xml\n",
		"an unknown loglevel":               "loglevel: verbose\n",
		"an unknown target loglevel":        "targets:\n  t: {plugin: a/b, loglevel: loud}\n",
		"a negative concurrency":            "concurrency: -1\n",
		"a fractional concurrency":          "concurrency: 1.5\n",
		"a concurrency word":                "concurrency: many\n",
		"write as a word":                   "write: always\n",
		"invasive as a string":              "targets:\n  t: {plugin: a/b, invasive: \"true\"}\n",
		"an unknown ai provider":            "ai_provider: gemini\n",
		"an ai timeout with no unit":        "ai_timeout: \"30\"\n",
		"an ai timeout in words":            "vars: {ai_timeout: 30 seconds}\n",
		"a negative ai_max_tokens":          "ai_max_tokens: -1\n",
		"a fractional ai_max_tokens":        "vars: {ai_max_tokens: 2.5}\n",
		"a hub url that is not a url":       "hub-url: \"not a url\"\n",
		"targets that are a list":           "targets: [a, b]\n",
	} {
		t.Run(name, func(t *testing.T) {
			if err := checkYAML(t, schema, doc); err == nil {
				t.Errorf("schema accepts:\n%s", doc)
			}
		})
	}
}

// The configs pvtr init writes validate against the schema.
func TestConfigSchema_AcceptsWhatInitWrites(t *testing.T) {
	schema := compiledSchema(t)
	for _, args := range [][]string{
		{"init", "--plugin", "openssf/github-repo", "--catalog", "osps-baseline", "--applicability", "maturity-1"},
		{"init", "--plugin", "openssf/github-repo", "--plugin", "acme/scanner"},
	} {
		t.Run(strings.Join(args[1:], " "), func(t *testing.T) {
			dir := t.TempDir()
			wd, _ := os.Getwd()
			if err := os.Chdir(dir); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chdir(wd) })
			viper.Reset()
			t.Cleanup(viper.Reset)

			var buf bytes.Buffer
			c := schemaCLI()
			c.rootCmd.SetOut(&buf)
			c.rootCmd.SetErr(&buf)
			c.rootCmd.SetArgs(append(args, "--binaries-path", filepath.Join(dir, "bin")))
			if code := c.execute(); code != 0 {
				t.Fatalf("init exit %d:\n%s", code, buf.String())
			}
			data, err := os.ReadFile(filepath.Join(dir, "config.yml"))
			if err != nil {
				t.Fatal(err)
			}
			if err := checkYAML(t, schema, string(data)); err != nil {
				t.Errorf("pvtr init's config is rejected: %v\n%s", err, data)
			}
		})
	}
}

// The example configs in the README validate against the schema.
func TestConfigSchema_AcceptsTheReadmeExamples(t *testing.T) {
	schema := compiledSchema(t)
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)```ya?ml\n(.*?)```").FindAllStringSubmatch(string(readme), -1)
	checked := 0
	for _, block := range blocks {
		if !strings.Contains(block[1], "targets:") {
			continue
		}
		checked++
		if err := checkYAML(t, schema, block[1]); err != nil {
			t.Errorf("README example rejected: %v\n%s", err, block[1])
		}
	}
	if checked == 0 {
		t.Fatal("found no example config in the README")
	}
}

// --- The rules the schema mirrors, each checked against the code it copies.

// output: the schema accepts a value exactly when config.NewConfig does.
func TestSDKMirror_SchemaOutput(t *testing.T) {
	schema := compiledSchema(t)
	values := []string{"yaml", "json", "sarif", "gemara", "YAML", " Json ", "\tsarif", "", "  ", "xml", "jsonl", "json yaml", "yml", "ya ml", "gemara\n"}
	for _, value := range values {
		viper.Reset()
		viper.Set("output", value)
		sdkAccepts := config.NewConfig(nil).Error == nil
		doc, _ := json.Marshal(map[string]any{"output": value})
		schemaAccepts := checkYAML(t, schema, string(doc)) == nil
		if sdkAccepts != schemaAccepts {
			t.Errorf("output %q: config.NewConfig accepts = %v, schema accepts = %v", value, sdkAccepts, schemaAccepts)
		}
	}
	viper.Reset()
}

// loglevel: the schema accepts a value exactly when hclog recognizes it.
func TestSDKMirror_SchemaLogLevel(t *testing.T) {
	schema := compiledSchema(t)
	values := []string{"trace", "debug", "info", "warn", "error", "off", "ERROR", " Info ", "Warn\n", "warning", "verbose", "fatal", "", "none", "err"}
	for _, value := range values {
		hclogAccepts := hclog.LevelFromString(value) != hclog.NoLevel
		doc, _ := json.Marshal(map[string]any{"loglevel": value})
		schemaAccepts := checkYAML(t, schema, string(doc)) == nil
		if hclogAccepts != schemaAccepts {
			t.Errorf("loglevel %q: hclog accepts = %v, schema accepts = %v", value, hclogAccepts, schemaAccepts)
		}
	}
}

// concurrency: the schema accepts a value exactly when checkConcurrency, which
// mirrors pvtr run, finds nothing wrong with it.
func TestSDKMirror_SchemaConcurrency(t *testing.T) {
	schema := compiledSchema(t)
	values := []string{"0", "1", "8", "100", "-1", "1.5", "2.0", `"3"`, `"+3"`, `"-0"`, `"-1"`, `" 3"`, `"3.0"`, `"many"`, `""`, "true", "1e2"}
	for _, value := range values {
		doc := "concurrency: " + value + "\n"
		viper.Reset()
		viper.SetConfigType("yaml")
		if err := viper.ReadConfig(strings.NewReader(doc)); err != nil {
			t.Fatal(err)
		}
		var report validationReport
		checkConcurrency(&report)
		pvtrAccepts := len(report.Findings) == 0
		schemaAccepts := checkYAML(t, schema, doc) == nil
		if pvtrAccepts != schemaAccepts {
			t.Errorf("concurrency %s: pvtr accepts = %v, schema accepts = %v", value, pvtrAccepts, schemaAccepts)
		}
	}
	viper.Reset()
}

// ai_provider: the schema accepts a value exactly when the SDK's AI client
// does.
func TestSDKMirror_SchemaAIProvider(t *testing.T) {
	schema := compiledSchema(t)
	values := []string{"openai", "anthropic", "OpenAI", " Anthropic ", "gemini", "", "open ai", "azure", "openai\n"}
	for _, value := range values {
		_, err := ai.NewClientWithAIConfig(ai.Config{Provider: ai.Provider(value), Model: "m", APIKey: "k"})
		sdkAccepts := err == nil
		doc, _ := json.Marshal(map[string]any{"ai_provider": value})
		schemaAccepts := checkYAML(t, schema, string(doc)) == nil
		if sdkAccepts != schemaAccepts {
			t.Errorf("ai_provider %q: SDK accepts = %v (%v), schema accepts = %v", value, sdkAccepts, err, schemaAccepts)
		}
	}
}

// longDigitRun matches a number with more than 5 digits.
var longDigitRun = regexp.MustCompile(`[0-9]{6,}`)

// ai_timeout: the schema's pattern accepts a value exactly when
// time.ParseDuration does, for durations in time.Duration's range.
func TestSDKMirror_SchemaAITimeout(t *testing.T) {
	pattern := regexp.MustCompile(durationPattern)
	values := []string{
		"0", "+0", "-0", "30s", "1m30s", "1h2m3s4ms5us6ns", "1.5s", ".5s", "1.s", "2µs", "2μs", "-1s", "+1h",
		"", "30", "s", "1x", "1 s", "1s ", "1.5", "..5s", "1.2.3s", "1ss", "1sm", "0s", "00", "1e3s", "-", "+",
	}
	// Too long for time.Duration: the pattern accepts the form, and pvtr
	// rejects the size when it reads the value.
	if overflow := "10000000000s"; !pattern.MatchString(overflow) {
		t.Errorf("pattern rejects the well formed %q", overflow)
	}
	for _, value := range values {
		_, err := time.ParseDuration(value)
		if goAccepts, schemaAccepts := err == nil, pattern.MatchString(value); goAccepts != schemaAccepts {
			t.Errorf("ai_timeout %q: time.ParseDuration accepts = %v, schema accepts = %v", value, goAccepts, schemaAccepts)
		}
	}
}

// FuzzSchemaAITimeout checks the duration pattern against time.ParseDuration
// on any string made of the characters a duration uses. The pattern checks
// form, not size, so inputs that could add up past time.Duration's range
// (about 292 years) are skipped: numbers of at most 5 digits, and a short
// input, keep the total well inside it.
func FuzzSchemaAITimeout(f *testing.F) {
	pattern := regexp.MustCompile(durationPattern)
	for _, seed := range []string{"0", "1m30s", ".5s", "1.s", "-2µs", "1e3s", "+", "1.2.3s"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		if strings.Trim(value, "0123456789.+-nsuµμmh") != "" || len(value) > 24 || longDigitRun.MatchString(value) {
			return
		}
		_, err := time.ParseDuration(value)
		if goAccepts, schemaAccepts := err == nil, pattern.MatchString(value); goAccepts != schemaAccepts {
			t.Errorf("%q: time.ParseDuration accepts = %v, pattern accepts = %v", value, goAccepts, schemaAccepts)
		}
	})
}

// The keys the schema lets a target hold are keys pvtr reads from a target:
// each one set on a target shows up in what the SDK resolves for it.
func TestSDKMirror_SchemaTargetKeys(t *testing.T) {
	targetProps := targetSchema()["properties"].(map[string]any)
	var keys []string
	for k := range targetProps {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"invasive", "loglevel", "plugin", "policy", "vars", "version"}; !slices.Equal(keys, want) {
		t.Fatalf("target keys = %v, want %v; add a check below for a new key", keys, want)
	}

	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigType("yaml")
	if err := viper.ReadConfig(strings.NewReader(`
targets:
  svc:
    plugin: acme/scanner
    version: "1.4.0"
    loglevel: debug
    invasive: true
    vars: {repo: widgets}
    policy:
      catalogs: [cat-a]
      applicability: one two
`)); err != nil {
		t.Fatal(err)
	}
	viper.Set("service", "svc")
	cfg := config.NewConfig(nil)
	if cfg.Error != nil {
		t.Fatal(cfg.Error)
	}
	if got := config.GetServicePlugin("svc"); got != "acme/scanner" {
		t.Errorf("plugin = %q", got)
	}
	if got := config.GetServiceVersion("svc"); got != "1.4.0" {
		t.Errorf("version = %q", got)
	}
	if cfg.LogLevel != "debug" || !cfg.Invasive || cfg.Vars["repo"] != "widgets" {
		t.Errorf("loglevel = %q, invasive = %v, vars = %v", cfg.LogLevel, cfg.Invasive, cfg.Vars)
	}
	if !slices.Equal(cfg.Policy.ControlCatalogs, []string{"cat-a"}) {
		t.Errorf("catalogs = %v", cfg.Policy.ControlCatalogs)
	}
	// A policy list given as one string is split on spaces, which is why the
	// schema accepts a string there.
	if !slices.Equal(cfg.Policy.Applicability, []string{"one", "two"}) {
		t.Errorf("applicability = %v, want the string split on spaces", cfg.Policy.Applicability)
	}
}

// An unquoted version is a number, and pvtr reads 1.10 as "1.1": the reason
// the schema wants a string.
func TestSDKMirror_SchemaUnquotedVersion(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigType("yaml")
	if err := viper.ReadConfig(strings.NewReader("targets:\n  svc:\n    plugin: a/b\n    version: 1.10\n")); err != nil {
		t.Fatal(err)
	}
	if got := config.GetServiceVersion("svc"); got != "1.1" {
		t.Errorf("version = %q; the schema's advice to quote it assumes 1.1", got)
	}
}

// For mistakes both can see, the schema and pvtr config validate agree: each
// config here makes validate report a finding at the scope given, and the
// schema rejects it.
func TestConfigSchema_AgreesWithValidate(t *testing.T) {
	schema := compiledSchema(t)
	for _, tc := range []struct {
		doc, scope string
	}{
		{"output: xml\ntargets:\n  t: {plugin: a/b, policy: {catalogs: [c], applicability: [x]}}\n", "output"},
		{"loglevel: loud\ntargets:\n  t: {plugin: a/b, policy: {catalogs: [c], applicability: [x]}}\n", "loglevel"},
		{"concurrency: -2\ntargets:\n  t: {plugin: a/b, policy: {catalogs: [c], applicability: [x]}}\n", "concurrency"},
		{"targets:\n  t: {policy: {catalogs: [c], applicability: [x]}}\n", "targets.t"},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "pvtr.yml")
			if err := os.WriteFile(path, []byte(tc.doc), 0o600); err != nil {
				t.Fatal(err)
			}
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.SetConfigFile(path)
			if err := viper.ReadInConfig(); err != nil {
				t.Fatal(err)
			}
			viper.Set("config", path)
			viper.Set("binaries-path", filepath.Join(dir, "bin"))
			report := validateConfig("")
			found := false
			for _, f := range report.Findings {
				found = found || f.Scope == tc.scope
			}
			if !found {
				t.Errorf("validate reports nothing at %s: %+v", tc.scope, report.Findings)
			}
			if err := checkYAML(t, schema, tc.doc); err == nil {
				t.Errorf("schema accepts what validate reports at %s", tc.scope)
			}
		})
	}
}

func TestCaseInsensitive(t *testing.T) {
	for word, want := range map[string]string{
		"json":    "[jJ][sS][oO][nN]",
		"a-1":     "[aA]-1",
		"x.y":     `[xX]\.[yY]`,
		"":        "",
		"Off":     "[oO][fF][fF]",
		"sarif2":  "[sS][aA][rR][iI][fF]2",
		"a+b(c)*": `[aA]\+[bB]\([cC]\)\*`,
	} {
		got := caseInsensitive(word)
		if got != want {
			t.Errorf("caseInsensitive(%q) = %q, want %q", word, got, want)
		}
		re := regexp.MustCompile("^" + got + "$")
		for _, form := range []string{word, strings.ToUpper(word), strings.ToLower(word)} {
			if !re.MatchString(form) {
				t.Errorf("%q does not match %q", got, form)
			}
		}
	}
}

func TestAnyCase(t *testing.T) {
	strict := anyCase([]string{"a", "bc"}, false)
	blank := anyCase([]string{"a", "bc"}, true)
	if enum := strict[0].(map[string]any)["enum"].([]string); !slices.Equal(enum, []string{"a", "bc"}) {
		t.Errorf("enum = %v", enum)
	}
	strictRe := regexp.MustCompile(strict[1].(map[string]any)["pattern"].(string))
	blankRe := regexp.MustCompile(blank[1].(map[string]any)["pattern"].(string))
	for value, want := range map[string][2]bool{
		"a": {true, true}, " BC ": {true, true}, "": {false, true}, "  ": {false, true}, "abc": {false, false}, "b": {false, false},
	} {
		if got := [2]bool{strictRe.MatchString(value), blankRe.MatchString(value)}; got != want {
			t.Errorf("%q matches strict, blank = %v, want %v", value, got, want)
		}
	}
}

// Every top-level key the schema describes is one pvtr or the SDK reads: each
// is set in a config file read the way pvtr reads one, and the value shows up
// where pvtr run uses it. The key list is pinned, so a key added to the
// schema needs a check here.
func TestSDKMirror_SchemaTopLevelKeys(t *testing.T) {
	props := schemaCLI().configSchema()["properties"].(map[string]any)
	var keys []string
	for k := range props {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	want := []string{
		"ai_api_key", "ai_base_url", "ai_max_tokens", "ai_model", "ai_provider", "ai_timeout",
		"autoinstall", "benchmark", "benchmark-payload-only", "binaries-path", "concurrency",
		"hub-url", "include-payload", "invasive", "loglevel", "output", "policy", "service",
		"services", "target", "targets", "vars", "write", "write-directory",
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("top-level keys = %v\nwant %v; add a check below for a new key", keys, want)
	}

	read := func(t *testing.T, doc string) config.Config {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yml")
		if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		viper.Reset()
		t.Cleanup(viper.Reset)
		viper.SetConfigFile(path)
		if err := viper.ReadInConfig(); err != nil {
			t.Fatal(err)
		}
		return config.NewConfig(nil)
	}
	const target = "targets:\n  svc:\n    plugin: a/b\n    policy: {catalogs: [c], applicability: [x]}\n"

	t.Run("run settings", func(t *testing.T) {
		c := read(t, target+`
target: svc
loglevel: debug
output: json
write: false
write-directory: out
include-payload: true
invasive: true
benchmark: true
benchmark-payload-only: true
vars: {org: acme}
`)
		if config.TargetName() != "svc" || c.ServiceName != "svc" {
			t.Errorf("target: TargetName = %q", config.TargetName())
		}
		if c.LogLevel != "debug" || c.Output != "json" || c.Write || c.WriteDirectory != "out" {
			t.Errorf("loglevel %q, output %q, write %v, write-directory %q", c.LogLevel, c.Output, c.Write, c.WriteDirectory)
		}
		if !c.IncludePayload || !c.Invasive || !c.Benchmark || !c.BenchmarkPayloadOnly {
			t.Errorf("include-payload %v, invasive %v, benchmark %v, benchmark-payload-only %v", c.IncludePayload, c.Invasive, c.Benchmark, c.BenchmarkPayloadOnly)
		}
		if c.Vars["org"] != "acme" {
			t.Errorf("vars = %v", c.Vars)
		}
	})
	t.Run("policy", func(t *testing.T) {
		c := read(t, "target: svc\npolicy: {catalogs: [top], applicability: [all]}\ntargets:\n  svc: {plugin: a/b}\n")
		if c.Error != nil || c.Policy.ControlCatalogs[0] != "top" || c.Policy.Applicability[0] != "all" {
			t.Errorf("policy = %+v, err = %v", c.Policy, c.Error)
		}
	})
	t.Run("services and service", func(t *testing.T) {
		read(t, "service: legacy\nservices:\n  legacy: {plugin: a/b}\n")
		if config.TargetName() != "legacy" || config.GetServicePlugin("legacy") != "a/b" {
			t.Errorf("TargetName = %q, plugin = %q", config.TargetName(), config.GetServicePlugin("legacy"))
		}
	})
	t.Run("harness settings", func(t *testing.T) {
		read(t, target+"autoinstall: true\nbinaries-path: /opt/plugins\nhub-url: https://hub.example.com\nconcurrency: 7\n")
		if !config.AutoInstall() || config.GetBinariesPath() != "/opt/plugins" || harness.HubURL() != "https://hub.example.com" {
			t.Errorf("autoinstall %v, binaries-path %q, hub-url %q", config.AutoInstall(), config.GetBinariesPath(), harness.HubURL())
		}
		if got := viper.GetString("concurrency"); got != "7" {
			t.Errorf("concurrency = %q", got)
		}
	})
	t.Run("ai settings at the top level", func(t *testing.T) {
		c := read(t, target+"target: svc\nai_provider: openai\nai_model: m\nai_api_key: k\nai_base_url: https://ai.example.com\nai_timeout: 45s\nai_max_tokens: 99\n")
		aiConfig, configured, err := provider.ConfigFromSDKConfig(c)
		if err != nil || !configured {
			t.Fatalf("configured %v, err %v", configured, err)
		}
		if aiConfig.Provider != "openai" || aiConfig.Model != "m" || aiConfig.APIKey != "k" || aiConfig.BaseURL != "https://ai.example.com" ||
			aiConfig.Timeout != 45*time.Second || aiConfig.MaxTokens != 99 {
			t.Errorf("ai config = %+v", aiConfig)
		}
	})
	t.Run("ai settings in vars", func(t *testing.T) {
		c := read(t, "target: svc\ntargets:\n  svc:\n    plugin: a/b\n    policy: {catalogs: [c], applicability: [x]}\n    vars: {ai_provider: anthropic, ai_model: m, ai_api_key: k, ai_max_tokens: 7}\n")
		aiConfig, configured, err := provider.ConfigFromSDKConfig(c)
		if err != nil || !configured || aiConfig.Provider != "anthropic" || aiConfig.MaxTokens != 7 {
			t.Errorf("ai config = %+v, configured %v, err %v", aiConfig, configured, err)
		}
	})
}

// The schema's defaults are what pvtr run uses when a key is left out.
func TestSDKMirror_SchemaDefaultsInUse(t *testing.T) {
	props := schemaCLI().configSchema()["properties"].(map[string]any)
	if got := props["hub-url"].(map[string]any)["default"]; got != harness.DefaultHubURL {
		t.Errorf("hub-url default = %v, the SDK's is %v", got, harness.DefaultHubURL)
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("service", "svc")
	viper.Set("policy.catalogs", []string{"c"})
	viper.Set("policy.applicability", []string{"x"})
	c := config.NewConfig(nil)
	if want := props["output"].(map[string]any)["default"]; c.Output != want {
		t.Errorf("output with nothing set = %q, the schema says %v", c.Output, want)
	}
	if want := props["loglevel"].(map[string]any)["default"]; !strings.EqualFold(c.LogLevel, toString(want)) {
		t.Errorf("loglevel with nothing set = %q, the schema says %v", c.LogLevel, want)
	}
}

// validateYAML runs pvtr config validate's checks on a config file holding doc.
func validateYAML(t *testing.T, doc string) validationReport {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "pvtr.yml")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.SetConfigFile(path)
	if err := viper.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	viper.Set("config", path)
	viper.Set("binaries-path", filepath.Join(dir, "bin"))
	return validateConfig("")
}

// findingAt returns the finding at scope, if any.
func findingAt(report validationReport, scope string) (finding, bool) {
	for _, f := range report.Findings {
		if f.Scope == scope {
			return f, true
		}
	}
	return finding{}, false
}

func TestValidate_UnknownTargetKeys(t *testing.T) {
	for _, tc := range []struct {
		name, doc, scope, message string
	}{
		{"a misspelled policy", "targets:\n  t:\n    plugin: a/b\n    polcy: {catalogs: [c], applicability: [x]}\n",
			"targets.t.polcy", `pvtr does not read "polcy" here, so it is ignored; did you mean "policy"?`},
		{"a misspelled plugin next to the plugin", "targets:\n  t:\n    plugin: a/b\n    plugn: c/d\n",
			"targets.t.plugn", `did you mean "plugin"?`},
		{"a misspelled version", "targets:\n  t:\n    plugin: a/b\n    verison: \"1.0\"\n",
			"targets.t.verison", `did you mean "version"?`},
		{"a key in another case", "targets:\n  t:\n    plugin: a/b\n    Vars: {a: 1}\n    LogLevel: debug\n", "", ""},
		{"a key that is nothing like one", "targets:\n  t:\n    plugin: a/b\n    color: red\n",
			"targets.t.color", "use one of: invasive, loglevel, plugin, policy, vars, version"},
		{"a misspelled catalogs", "targets:\n  t:\n    plugin: a/b\n    policy: {catalog: [c], applicability: [x]}\n",
			"targets.t.policy.catalog", `did you mean "catalogs"?`},
		{"a misspelled applicability", "targets:\n  t:\n    plugin: a/b\n    policy: {catalogs: [c], aplicability: [x]}\n",
			"targets.t.policy.aplicability", `did you mean "applicability"?`},
		{"under the legacy services key", "services:\n  t:\n    plugin: a/b\n    polcy: {}\n",
			"services.t.polcy", `did you mean "policy"?`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := validateYAML(t, tc.doc)
			var unknown []finding
			for _, f := range report.Findings {
				if strings.Contains(f.Message, "does not read") {
					unknown = append(unknown, f)
				}
			}
			if tc.scope == "" {
				if len(unknown) != 0 {
					t.Errorf("known keys were reported: %+v", unknown)
				}
				return
			}
			f, ok := findingAt(report, tc.scope)
			if !ok || f.Severity != severityWarning || !strings.Contains(f.Message, tc.message) {
				t.Errorf("finding at %s = %+v, %v; want a warning containing %q (all: %+v)", tc.scope, f, ok, tc.message, report.Findings)
			}
			if len(unknown) != 1 {
				t.Errorf("want one unknown key reported, got %+v", unknown)
			}
		})
	}
}

// An unknown key is a warning, not an error: pvtr run ignores it, so a
// config whose only problem is one still passes validate.
func TestValidate_UnknownKeyAloneIsAWarning(t *testing.T) {
	report := validateYAML(t, "targets:\n  t:\n    plugin: a/b\n    polcy: {}\n    policy: {catalogs: [c], applicability: [x]}\n")
	if _, ok := findingAt(report, "targets.t.polcy"); !ok {
		t.Fatalf("no finding for polcy: %+v", report.Findings)
	}
	for _, f := range report.Findings {
		if f.Severity == severityError && f.Scope != "targets.t" {
			t.Errorf("unexpected error %+v", f)
		}
	}
}

// validate and the schema agree on which keys a target and a policy may
// hold: validate warns about a key exactly when the schema rejects it.
func TestValidate_UnknownKeysAgreeWithTheSchema(t *testing.T) {
	schema := compiledSchema(t)
	for _, key := range []string{"plugin", "version", "policy", "vars", "loglevel", "invasive", "polcy", "plugins", "catalogs", "applicability", "write", "output", "target", "x"} {
		value := map[string]string{
			"plugin": "c/d", "version": `"1.0"`, "policy": "{catalogs: [c], applicability: [x]}", "vars": "{a: 1}",
			"loglevel": "info", "invasive": "true",
		}[key]
		if value == "" {
			value = "\"v\""
		}
		doc := "targets:\n  t:\n    plugin: a/b\n"
		if key != "plugin" {
			doc += "    " + key + ": " + value + "\n"
		}
		_, warned := findingAt(validateYAML(t, doc), "targets.t."+key)
		rejected := checkYAML(t, schema, doc) != nil
		if warned != rejected {
			t.Errorf("target key %q: validate warns = %v, schema rejects = %v", key, warned, rejected)
		}
	}
	for _, key := range []string{"catalogs", "applicability", "catalog", "groups"} {
		doc := "targets:\n  t:\n    plugin: a/b\n    policy:\n      " + key + ": [v]\n"
		_, warned := findingAt(validateYAML(t, doc), "targets.t.policy."+key)
		rejected := checkYAML(t, schema, doc) != nil
		if warned != rejected {
			t.Errorf("policy key %q: validate warns = %v, schema rejects = %v", key, warned, rejected)
		}
	}
}

func TestEditDistance(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"", "", 0}, {"a", "", 1}, {"", "abc", 3}, {"policy", "policy", 0}, {"polcy", "policy", 1},
		{"plugn", "plugin", 1}, {"verison", "version", 2}, {"kitten", "sitting", 3}, {"catalog", "catalogs", 1},
		{"ünï", "uni", 2},
	} {
		if got := editDistance(tc.a, tc.b); got != tc.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
		if got := editDistance(tc.b, tc.a); got != tc.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d (not symmetric)", tc.b, tc.a, got, tc.want)
		}
	}
}

func TestClosestKey(t *testing.T) {
	known := []string{"invasive", "loglevel", "plugin", "policy", "vars", "version"}
	for key, want := range map[string]string{
		"polcy": "policy", "POLCY": "policy", "plugins": "plugin", "var": "vars", "verison": "version",
		"log-level": "loglevel", "color": "", "invasiveness": "", "": "",
		// Three edits away is too far to suggest.
		"plu": "", "lglvl": "",
	} {
		if got := closestKey(key, known); got != want {
			t.Errorf("closestKey(%q) = %q, want %q", key, got, want)
		}
	}
}

// Several unknown keys are reported in name order, so the output is stable.
func TestValidate_UnknownKeysInOrder(t *testing.T) {
	report := validateYAML(t, "targets:\n  t:\n    plugin: a/b\n    zeta: 1\n    alpha: 2\n    mid: 3\n")
	var scopes []string
	for _, f := range report.Findings {
		if strings.Contains(f.Message, "does not read") {
			scopes = append(scopes, f.Scope)
		}
	}
	if want := []string{"targets.t.alpha", "targets.t.mid", "targets.t.zeta"}; !slices.Equal(scopes, want) {
		t.Errorf("unknown keys reported as %v, want %v", scopes, want)
	}
}
