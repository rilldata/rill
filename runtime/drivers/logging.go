package drivers

import "github.com/rilldata/rill/runtime/pkg/sqlstring"

// SanitizeArgsForLogging returns a version of a query's arguments that is safe to log, for drivers that log queries.
// If the query may involve credentials, such as a SET of a credential setting or a call to s3(), every argument is masked,
// since the arguments may be the credential values.
// Use it together with Dialect.SanitizeQueryForLogging for the query itself.
func SanitizeArgsForLogging(query string, args []any) []any {
	if len(args) == 0 || !sqlstring.MayHoldCredentials(query) {
		return args
	}
	res := make([]any, len(args))
	for i := range res {
		res[i] = "***"
	}
	return res
}
