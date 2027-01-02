package cmd

import (
	"fmt"

	"github.com/privateerproj/privateer-sdk/command"
)

// exitCodeError carries a pvtr exit code through Cobra's error return path.
// Matching *exitCodeError via errors.As in CLI.execute() avoids misreading
// foreign errors (such as *exec.ExitError) that also implement ExitCode() int.
type exitCodeError struct {
	code      int
	err       error
	silent    bool
	hideUsage bool
}

func (e *exitCodeError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("command exited with code %d", e.code)
}

func (e *exitCodeError) Unwrap() error  { return e.err }
func (e *exitCodeError) ExitCode() int  { return e.code }
func (e *exitCodeError) isSilent() bool { return e.silent }

func newInternalError(format string, args ...any) error {
	return &exitCodeError{
		code: int(command.InternalError),
		err:  fmt.Errorf(format, args...),
	}
}

func newBadUsageError(err error) error {
	return &exitCodeError{
		code: int(command.BadUsage),
		err:  err,
	}
}

func newBadUsageErrorNoUsage(err error) error {
	return &exitCodeError{
		code:      int(command.BadUsage),
		err:       err,
		hideUsage: true,
	}
}

// newNoTestsError is an error that exits with command.NoTests: nothing was
// evaluated, so there is nothing to pass.
func newNoTestsError(format string, args ...any) error {
	return &exitCodeError{
		code: int(command.NoTests),
		err:  fmt.Errorf(format, args...),
	}
}

func newSilentExitError(code int) error {
	return &exitCodeError{
		code:   code,
		silent: true,
	}
}
