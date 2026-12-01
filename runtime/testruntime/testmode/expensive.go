package testmode

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/joho/godotenv"
)

// modeEnviromentVariable is the environment variable that controls the test mode.
const modeEnvironmentVariable = "RILL_RUNTIME_TEST_MODE"

// Valid values for the RILL_RUNTIME_TEST_MODE environment variable.
const (
	// modeExpensive runs expensive tests, but skips evals.
	modeExpensive = "expensive"
	// modeEval runs evals and expensive tests.
	modeEval = "eval"
)

// validModes is the set of valid test modes.
var validModes = map[string]bool{
	"":            true,
	modeExpensive: true,
	modeEval:      true,
}

// Expensive marks the test as an expensive operation.
// Expensive tests only run when the environment variable RILL_RUNTIME_TEST_MODE is set to "expensive" or "eval".
// They will error if the environment variable is not set, unless the -short flag is used, in which case they are skipped.
func Expensive(t TestingT) {
	// Skip expensive tests in short mode.
	if testing.Short() {
		t.SkipNow()
	}

	// Fail if running an expensive test without the env var set.
	if mode := Mode(t); mode != modeExpensive && mode != modeEval {
		t.Errorf("expensive tests are disabled; set %s=expensive to enable", modeEnvironmentVariable)
		t.FailNow()
	}
}

// Eval marks the test as an eval, i.e. a test that makes live LLM completions.
// Evals are expensive, and their outcome depends on the model's answers,
// so they run in a separate scheduled CI workflow instead of with the other expensive tests.
// Evals only run when the environment variable RILL_RUNTIME_TEST_MODE=eval is set.
// They are skipped when it is set to "expensive" or when the -short flag is used,
// and they error if the environment variable is not set.
func Eval(t TestingT) {
	// Skip evals in short mode.
	if testing.Short() {
		t.SkipNow()
	}

	// Skip evals in the expensive test suite, and fail if running an eval without the env var set.
	switch Mode(t) {
	case modeEval:
		return
	case modeExpensive:
		t.Skipf("evals make live LLM completions and only run with %s=eval", modeEnvironmentVariable)
	default:
		t.Errorf("evals are disabled; set %s=eval to enable", modeEnvironmentVariable)
		t.FailNow()
	}
}

// Mode returns the current test mode set in the RILL_RUNTIME_TEST_MODE environment variable.
// Currently valid values are "" (default), "expensive" and "eval".
func Mode(t TestingT) string {
	// Load variable
	loadDotEnv(t)
	val := os.Getenv(modeEnvironmentVariable)

	// Validate value
	if !validModes[val] {
		t.Errorf("invalid value for environment variable %s: %s", modeEnvironmentVariable, val)
		t.FailNow()
	}

	return val
}

// TestingT is an interface that matches *testing.T and *testing.B.
type TestingT interface {
	SkipNow()
	Skipf(format string, args ...any)
	FailNow()
	Errorf(format string, args ...any)
}

// loadDotEnv loads the .env file at the repo root (if any).
func loadDotEnv(t TestingT) {
	_, currentFile, _, _ := runtime.Caller(0)
	envPath := filepath.Join(currentFile, "..", "..", "..", "..", ".env")
	_, err := os.Stat(envPath)
	if err == nil {
		err = godotenv.Load(envPath)
		if err != nil {
			t.Errorf("error loading .env file: %w", err)
			t.FailNow()
		}
	}
}
