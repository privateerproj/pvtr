#!/bin/sh

STATUS=0

# expect_exit asserts that the previous command's exit code matches.
# Usage: expect_exit <expected_code> <actual_code> <description>
expect_exit() {
  expected=$1
  actual=$2
  description=$3
  if [ "$actual" -ne "$expected" ]; then
    echo "ERROR: $description: expected exit $expected, got $actual"
    STATUS=1
  fi
}

# Require GITHUB_TOKEN to be set
if [ -z "$GITHUB_TOKEN" ]; then
  echo "ERROR: GITHUB_TOKEN environment variable is not set"
  echo "You can do the following to set it:"
  echo "  \`gh auth login\` and follow the prompts to authenticate with GitHub"
  echo "  export GITHUB_TOKEN=\$(gh auth token)"
  exit 1
fi

# Trace commands only from here on: the check above expands GITHUB_TOKEN, and
# set -x would print it. Keep the token out of every traced command below.
set -x

# Resolve script paths and isolate all test state inside a single temp dir.
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
CATALOG_PATH="$SCRIPT_DIR/data/OSPS_Baseline_2026_02.yaml"
if [ -z "${PVTR_BIN:-}" ]; then
  PVTR_BIN="$REPO_ROOT/pvtr"
  if [ ! -x "$PVTR_BIN" ] && [ -x "$REPO_ROOT/pvtr.exe" ]; then
    PVTR_BIN="$REPO_ROOT/pvtr.exe"
  fi
fi

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

# Run basic pvtr commands to verify installation
"$PVTR_BIN" completion || STATUS=1
"$PVTR_BIN" env || STATUS=1
"$PVTR_BIN" help || STATUS=1
"$PVTR_BIN" list || STATUS=1
"$PVTR_BIN" version || STATUS=1

# generate-plugin: exit-code contract checks.
# Codes are defined in privateer-sdk/shared/exitcodes.go (aliased in command/run.go):
#   TestPass=0  TestFail=1  Aborted=2  InternalError=3  BadUsage=4  NoTests=5

# BadUsage (4): no required flags supplied
"$PVTR_BIN" generate-plugin
expect_exit 4 $? "generate-plugin with no flags"

# BadUsage (4): some but not all required flags supplied
"$PVTR_BIN" generate-plugin --source-path="$CATALOG_PATH" --service-name=testsvc
expect_exit 4 $? "generate-plugin missing --organization"

# Set up a temp workspace for the remaining generate-plugin cases.
GP_WORK="$WORK_DIR/generate-plugin"
GP_TEMPLATES_OK="$GP_WORK/templates-ok"
GP_TEMPLATES_PARTIAL="$GP_WORK/templates-partial"
GP_OUT_HAPPY="$GP_WORK/out-happy"
GP_OUT_PARTIAL="$GP_WORK/out-partial"
GP_OUT_INTERNAL="$GP_WORK/out-internal"
mkdir -p "$GP_TEMPLATES_OK" "$GP_TEMPLATES_PARTIAL"

# Renderable template for the happy path.
printf 'service: {{.ServiceName}}\norg: {{.Organization}}\n' > "$GP_TEMPLATES_OK/info.yaml.tmpl"

# Same renderable template plus one with an unregistered template function so
# tmpl.Parse fails -- exercises the partial-templating path (TestFail).
cp "$GP_TEMPLATES_OK/info.yaml.tmpl" "$GP_TEMPLATES_PARTIAL/info.yaml.tmpl"
printf '{{ thisFunctionDoesNotExist "x" }}\n' > "$GP_TEMPLATES_PARTIAL/broken.tmpl"

# InternalError (3): catalog source path that does not exist
"$PVTR_BIN" generate-plugin \
  --source-path="$GP_WORK/does-not-exist.yaml" \
  --service-name=testsvc \
  --organization=testorg \
  --local-templates="$GP_TEMPLATES_OK" \
  --output-dir="$GP_OUT_INTERNAL"
expect_exit 3 $? "generate-plugin with bogus source-path"

# TestPass (0): real catalog, fully renderable templates
"$PVTR_BIN" generate-plugin \
  --source-path="$CATALOG_PATH" \
  --service-name=testsvc \
  --organization=testorg \
  --local-templates="$GP_TEMPLATES_OK" \
  --output-dir="$GP_OUT_HAPPY"
expect_exit 0 $? "generate-plugin happy path"

# TestFail (1): one template renders, the other fails to parse
"$PVTR_BIN" generate-plugin \
  --source-path="$CATALOG_PATH" \
  --service-name=testsvc \
  --organization=testorg \
  --local-templates="$GP_TEMPLATES_PARTIAL" \
  --output-dir="$GP_OUT_PARTIAL"
expect_exit 1 $? "generate-plugin partial templating failure"

# A failed template leaves the output untouched: the generator renders the
# whole scaffold before writing anything (privateerproj/privateer-sdk#586), so
# neither the catalog nor the template that rendered may be written.
if [ -d "$GP_OUT_PARTIAL" ] && [ -n "$(find "$GP_OUT_PARTIAL" -type f -print -quit)" ]; then
  echo "ERROR: partial-templating run wrote files despite a failed template:"
  find "$GP_OUT_PARTIAL" -type f
  STATUS=1
fi

PLUGIN_DIR="$WORK_DIR/plugins"
CONFIG_FILE="$WORK_DIR/test_config.yml"
RESULTS_DIR="$WORK_DIR/evaluation_results"

# Install the pvtr-github-repo-scanner plugin from grc.store, where it is
# published as openssf/github-repo. Unpinned on purpose: the test should break
# when the latest plugin stops working with pvtr, because users get the latest.
"$PVTR_BIN" install openssf/github-repo -b "$PLUGIN_DIR" || { echo "ERROR: Failed to install plugin"; exit 1; }

# Generate config for testing against the repo
# Tracing is disabled here to prevent GITHUB_TOKEN from appearing in logs
set +x
cat > "$CONFIG_FILE" <<EOF
loglevel: trace
write-directory: '${RESULTS_DIR}'
write: true
output: yaml
targets:
  pvtr:
    plugin: openssf/github-repo
    policy:
      catalogs:
        - osps-baseline-2026-02
      applicability:
        - Maturity Level 1
    vars:
      owner: privateerproj
      repo: pvtr
      token: "${GITHUB_TOKEN}"
EOF
set -x

# Run pvtr with the plugin.
# Test results themselves may pass or fail (exit 0 or 1) -- both are acceptable
# here. Anything higher (Aborted=2, InternalError=3, BadUsage=4) means the
# plugin itself tipped over and should fail the integration check.
"$PVTR_BIN" run -b "$PLUGIN_DIR" -c "$CONFIG_FILE"
RUN_EXIT=$?
if [ "$RUN_EXIT" -gt 1 ]; then
  echo "ERROR: pvtr run exited $RUN_EXIT (expected 0 or 1)"
  STATUS=1
fi

exit $STATUS
