package testmode_test

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/rilldata/rill/runtime/testruntime/testmode"
	"github.com/stretchr/testify/require"
)

func TestGates(t *testing.T) {
	cases := []struct {
		mode      string
		expensive string
		eval      string
	}{
		{mode: "", expensive: "fail", eval: "fail"},
		{mode: "expensive", expensive: "run", eval: "skip"},
		{mode: "eval", expensive: "run", eval: "run"},
		{mode: "invalid", expensive: "fail", eval: "fail"},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("mode=%q", tc.mode), func(t *testing.T) {
			t.Setenv("RILL_RUNTIME_TEST_MODE", tc.mode)

			// Both gates skip in short mode, regardless of the test mode.
			expensive, eval := tc.expensive, tc.eval
			if testing.Short() {
				expensive, eval = "skip", "skip"
			}
			require.Equal(t, expensive, gateOutcome(testmode.Expensive), "testmode.Expensive")
			require.Equal(t, eval, gateOutcome(testmode.Eval), "testmode.Eval")
		})
	}
}

// gateOutcome calls the gate and returns whether it let the test "run", or made it "skip" or "fail".
// Like testing.T, the recorder stops the calling goroutine on a skip or failure, so the gate is called in its own goroutine.
func gateOutcome(gate func(testmode.TestingT)) string {
	r := &recorder{outcome: "run"}
	done := make(chan struct{})
	go func() {
		defer close(done)
		gate(r)
	}()
	<-done
	return r.outcome
}

// recorder implements testmode.TestingT and records how a gate ended the test.
type recorder struct {
	outcome string
}

func (r *recorder) SkipNow() {
	r.outcome = "skip"
	runtime.Goexit()
}

func (r *recorder) Skipf(format string, args ...any) {
	r.SkipNow()
}

func (r *recorder) FailNow() {
	r.outcome = "fail"
	runtime.Goexit()
}

func (r *recorder) Errorf(format string, args ...any) {}
