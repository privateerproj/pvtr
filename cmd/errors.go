package cmd

import "fmt"

// exitCodeError carries a process exit code through Cobra's error return path
// so subcommands do not need to call os.Exit directly.
type exitCodeError struct {
	code   int
	err    error
	silent bool
}

func (e *exitCodeError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("command exited with code %d", e.code)
}

func (e *exitCodeError) Unwrap() error {
	return e.err
}
