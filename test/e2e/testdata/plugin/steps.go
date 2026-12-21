// The end to end test copies this file over the generated plugin's
// evaluation_plans/reusable_steps/steps.go. It keeps the name of the template's
// placeholder step, so the generated evaluation plan runs it unchanged, and
// reports whatever result the target's "outcome" var asks for.
package reusable_steps

import (
	"os"
	"time"

	"github.com/gemaraproj/go-gemara"

	"github.com/e2eorg/e2esvc/data"
)

// NotImplemented reports the result named by the outcome var.
func NotImplemented(payload data.Payload) (gemara.Result, string, gemara.ConfidenceLevel) {
	switch outcome := payload.Config.GetString("outcome"); outcome {
	case "pass":
		return gemara.Passed, "fixture passed", gemara.High
	case "fail":
		return gemara.Failed, "fixture failed", gemara.High
	case "review":
		return gemara.NeedsReview, "fixture needs review", gemara.Low
	case "panic":
		// A step that crashes takes the plugin process down with it.
		panic("fixture step panicked")
	case "slow":
		// Busy long enough for the test to interrupt the run. The file named
		// by busy_file marks the start, and the same name with .done the end.
		busy := payload.Config.GetString("busy_file")
		_ = os.WriteFile(busy, nil, 0o600)
		time.Sleep(3 * time.Second)
		_ = os.WriteFile(busy+".done", nil, 0o600)
		return gemara.Passed, "fixture finished after being busy", gemara.High
	default:
		return gemara.Unknown, "fixture got outcome " + outcome, gemara.Undetermined
	}
}
