// This file builds an installable executable that proves the configuration
// planner does not start a plugin, even if a binary is available.
package main

import "os"

func main() {
	if path := os.Getenv("PVTR_TEST_PLAN_PLUGIN_STARTED"); path != "" {
		if err := os.WriteFile(path, []byte("executed\n"), 0o600); err != nil {
			panic(err)
		}
	}
	panic("configuration planning must not execute plugins")
}
