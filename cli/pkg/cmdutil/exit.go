package cmdutil

// ExitCodeError is an error for which the CLI exits with Code instead of 1,
// for example to tell usage errors from failures.
type ExitCodeError struct {
	Code int
	Err  error
}

func (e *ExitCodeError) Error() string { return e.Err.Error() }

func (e *ExitCodeError) Unwrap() error { return e.Err }
