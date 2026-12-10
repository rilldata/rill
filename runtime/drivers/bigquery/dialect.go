package bigquery

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/timeutil"
)

// restrictedAliasCharactersRegex matches characters that are NOT supported in
// BigQuery flexible column names. See:
// https://cloud.google.com/bigquery/docs/schemas#flexible-column-names
var restrictedAliasCharactersRegex = regexp.MustCompile(`[!"$()*,./;?@\[\\\]^` + "`" + `{}~\s]+`)

type dialect struct {
	drivers.BaseDialect
}

var DialectBigQuery drivers.Dialect = func() drivers.Dialect {
	d := &dialect{}
	d.BaseDialect = drivers.NewBaseDialect(drivers.DialectNameBigQuery, BigQueryEscapeIdentifier, BigQueryEscapeIdentifier)
	return d
}()

// BigQueryEscapeIdentifier quotes an identifier with backticks.
// GoogleSQL quoted identifiers use the escape sequences of string literals and cannot contain raw newlines,
// so backslashes, backticks and newlines are backslash escaped.
// (Doubling a backtick does not escape it: it ends the identifier and starts another one.)
func BigQueryEscapeIdentifier(ident string) string {
	if ident == "" {
		return ident
	}
	return "`" + identifierEscaper.Replace(ident) + "`"
}

var identifierEscaper = strings.NewReplacer(`\`, `\\`, "`", "\\`", "\n", `\n`, "\r", `\r`)

// EscapeStringValue quotes s as a GoogleSQL string literal,
// which uses backslash escapes and cannot contain raw newlines.
func (d *dialect) EscapeStringValue(s string) string {
	return "'" + stringValueEscaper.Replace(s) + "'"
}

var stringValueEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`)

func (d *dialect) SanitizeDisplayName(alias string) string {
	return strings.TrimRight(restrictedAliasCharactersRegex.ReplaceAllString(alias, "__"), "_")
}

func (d *dialect) SupportsILike() bool { return false }

func (d *dialect) GetTimeDimensionParameter(typeCode runtimev1.Type_Code) string {
	if typeCode == runtimev1.Type_CODE_DATE {
		return "DATE(?)"
	}
	return "?"
}

func (d *dialect) SafeDivideExpression(numExpr, denExpr string) string {
	return fmt.Sprintf("SAFE_DIVIDE(%s, CAST(%s AS FLOAT64))", numExpr, denExpr)
}

func (d *dialect) OrderByExpression(name string, desc bool) string {
	res := d.EscapeIdentifier(name)
	if desc {
		res += " DESC"
	}
	res += " NULLS LAST"
	return res
}

func (d *dialect) OrderByAliasExpression(name string, desc bool) string {
	res := d.EscapeAlias(name)
	if desc {
		res += " DESC"
	}
	res += " NULLS LAST"
	return res
}

func (d *dialect) DimensionSelect(_ string, dim *runtimev1.MetricsViewSpec_Dimension) (dimSelect, unnestClause string, err error) {
	expr, err := d.MetricsViewDimensionExpression(dim)
	if err != nil {
		return "", "", fmt.Errorf("failed to get dimension expression: %w", err)
	}
	alias := d.EscapeAlias(dim.Name)
	if !dim.Unnest {
		return fmt.Sprintf(`(%s) AS %s`, expr, alias), "", nil
	}
	unnestColName := d.EscapeIdentifier(drivers.TempName(fmt.Sprintf("unnested_%s_", dim.Name)))
	return fmt.Sprintf(`%s AS %s`, unnestColName, alias), fmt.Sprintf(`, UNNEST(%s) AS %s`, expr, unnestColName), nil
}

// LateralUnnest returns a comma join with UNNEST. BigQuery exposes each element directly under the alias, so there is no tuple to index into.
func (d *dialect) LateralUnnest(expr, _, colName string) (tbl string, tupleStyle, auto bool, err error) {
	return fmt.Sprintf(`UNNEST(%s) AS %s`, expr, d.EscapeIdentifier(colName)), false, false, nil
}

func (d *dialect) ArrayAnyExpression(arrExpr, elemAlias string) (open, elem, closing string, ok bool) {
	elem = d.EscapeIdentifier(elemAlias)
	return fmt.Sprintf("EXISTS (SELECT 1 FROM UNNEST(%s) AS %s WHERE ", arrExpr, elem), elem, ")", true
}

func (d *dialect) JoinOnExpression(lhs, rhs string) string {
	// BigQuery requires plain equality for FULL joins
	return fmt.Sprintf("coalesce(CAST(%s AS STRING), '__rill_sentinel__') = coalesce(CAST(%s AS STRING), '__rill_sentinel__')", lhs, rhs)
}

func (d *dialect) DateTruncExpr(dim *runtimev1.MetricsViewSpec_Dimension, grain runtimev1.TimeGrain, tz string, firstDayOfWeek, firstMonthOfYear int) (string, error) {
	if tz == "UTC" || tz == "Etc/UTC" {
		tz = ""
	}
	if tz != "" {
		_, err := time.LoadLocation(tz)
		if err != nil {
			return "", fmt.Errorf("invalid time zone %q: %w", tz, err)
		}
	}

	// Multiples such as TIME_GRAIN_10_MINUTE bucket with the dialect's interval function instead of date_trunc.
	unit, n := timeutil.TimeGrainBase(grain)
	specifier := d.ConvertToDateTruncSpecifier(unit)
	// BigQuery's bare WEEK specifier truncates to Sunday-start weeks. Rill's firstDayOfWeek follows ISO 8601
	// (1=Monday, 7=Sunday, default 1), so map it to BigQuery's WEEK(<WEEKDAY>) form to keep them aligned.
	if grain == runtimev1.TimeGrain_TIME_GRAIN_WEEK {
		specifier = weekSpecifier(firstDayOfWeek)
	}

	var expr string
	if dim.Expression != "" {
		expr = fmt.Sprintf("(%s)", dim.Expression)
	} else {
		expr = d.EscapeIdentifier(dim.Column)
	}

	// BigQuery: TIMESTAMP_TRUNC(expr, SPECIFIER [, 'timezone'])
	// For DATE columns, explicitly cast to TIMESTAMP first to ensure the result is TIMESTAMP (not DATETIME).
	if dim.DataType != nil && dim.DataType.Code == runtimev1.Type_CODE_DATE {
		expr = fmt.Sprintf("TIMESTAMP(%s)", expr)
	}
	if n > 1 {
		// Multiples floor the unit within its parent (minutes within the hour, hours within the day) in the given zone.
		// TIMESTAMP_BUCKET is anchored on the UTC epoch, so it would misalign hour multiples in zones with a non-hour offset.
		parent := "DAY"
		if specifier == "MINUTE" {
			parent = "HOUR"
		}
		if tz == "" {
			return fmt.Sprintf("TIMESTAMP_ADD(TIMESTAMP_TRUNC(%s, %s), INTERVAL DIV(EXTRACT(%s FROM %s), %d) * %d %s)", expr, parent, specifier, expr, n, n, specifier), nil
		}
		if specifier == "HOUR" {
			// Hour multiples floor on the local wall clock, like the other dialects:
			// adding hours to local midnight as absolute time would be off by the DST shift on transition days.
			local := fmt.Sprintf("DATETIME(%s, '%s')", expr, tz)
			return fmt.Sprintf("TIMESTAMP(DATETIME_ADD(DATETIME_TRUNC(%s, DAY), INTERVAL DIV(EXTRACT(HOUR FROM %s), %d) * %d HOUR), '%s')", local, local, n, n, tz), nil
		}
		return fmt.Sprintf("TIMESTAMP_ADD(TIMESTAMP_TRUNC(%s, %s, '%s'), INTERVAL DIV(EXTRACT(%s FROM %s AT TIME ZONE '%s'), %d) * %d %s)", expr, parent, tz, specifier, expr, tz, n, n, specifier), nil
	}
	if tz == "" {
		if grain == runtimev1.TimeGrain_TIME_GRAIN_YEAR && firstMonthOfYear > 1 {
			offset := 13 - firstMonthOfYear
			// TIMESTAMP_ADD/TIMESTAMP_SUB don't support MONTH; wrap TIMESTAMP_TRUNC result in DATETIME() before DATETIME_SUB.
			return fmt.Sprintf("TIMESTAMP(DATETIME_SUB(DATETIME(TIMESTAMP_TRUNC(TIMESTAMP(DATETIME_ADD(DATETIME(%s, 'UTC'), INTERVAL %d MONTH), 'UTC'), %s), 'UTC'), INTERVAL %d MONTH), 'UTC')", expr, offset, specifier, offset), nil
		}
		return fmt.Sprintf("TIMESTAMP_TRUNC(%s, %s)", expr, specifier), nil
	}
	// TIMESTAMP_TRUNC natively accepts a timezone argument.
	if grain == runtimev1.TimeGrain_TIME_GRAIN_YEAR && firstMonthOfYear > 1 {
		offset := 13 - firstMonthOfYear
		// TIMESTAMP_ADD/TIMESTAMP_SUB don't support MONTH; wrap TIMESTAMP_TRUNC result in DATETIME() before DATETIME_SUB.
		return fmt.Sprintf("TIMESTAMP(DATETIME_SUB(DATETIME(TIMESTAMP_TRUNC(TIMESTAMP(DATETIME_ADD(DATETIME(%s, 'UTC'), INTERVAL %d MONTH), 'UTC'), %s, '%s'), 'UTC'), INTERVAL %d MONTH), 'UTC')", expr, offset, specifier, tz, offset), nil
	}
	return fmt.Sprintf("TIMESTAMP_TRUNC(%s, %s, '%s')", expr, specifier, tz), nil
}

func (d *dialect) DateDiff(grain runtimev1.TimeGrain, t1, t2 time.Time) (string, error) {
	unit := d.ConvertToDateTruncSpecifier(grain)
	return fmt.Sprintf("DATETIME_DIFF(DATETIME(CAST('%s' AS TIMESTAMP), 'UTC'), DATETIME(CAST('%s' AS TIMESTAMP), 'UTC'), %s)", t2.Format(time.RFC3339), t1.Format(time.RFC3339), unit), nil
}

func (d *dialect) IntervalSubtract(tsExpr, unitExpr string, grain runtimev1.TimeGrain) (string, error) {
	return fmt.Sprintf("TIMESTAMP(DATETIME_SUB(DATETIME(%s, 'UTC'), INTERVAL (%s) %s), 'UTC')", tsExpr, unitExpr, d.ConvertToDateTruncSpecifier(grain)), nil
}

func (d *dialect) SelectTimeRangeBins(start, end time.Time, grain runtimev1.TimeGrain, alias string, tz *time.Location, firstDay, firstMonth int) (string, []any, error) {
	g := timeutil.TimeGrainFromAPI(grain)
	start = timeutil.TruncateTime(start, g, tz, firstDay, firstMonth)
	startStr := start.Format(time.RFC3339)
	endStr := end.Format(time.RFC3339)
	tzStr := tz.String()
	unit, n := timeutil.TimeGrainBase(grain)
	switch {
	case unit == runtimev1.TimeGrain_TIME_GRAIN_HOUR && n > 1:
		// Hour multiples step on the local wall clock, like DateTruncExpr, so DST changes don't shift the bins.
		// They step from the bucket's wall-clock start, which is earlier than its local start time when it falls in a DST gap.
		// BigQuery has no DATETIME array generator, so offset the local start by a generated index.
		steps := int(end.Sub(start)/(time.Duration(n)*time.Hour)) + 2
		return fmt.Sprintf(
			"SELECT ts AS %s FROM (SELECT TIMESTAMP(DATETIME_ADD(DATETIME '%s', INTERVAL i * %d HOUR), '%s') AS ts FROM UNNEST(GENERATE_ARRAY(0, %d)) AS i) WHERE ts < TIMESTAMP '%s'",
			d.EscapeAlias(alias), timeutil.WallClockBucketStart(start, n, tz).Format(time.DateTime), n, tzStr, steps, endStr,
		), nil, nil
	case unit == runtimev1.TimeGrain_TIME_GRAIN_MILLISECOND,
		unit == runtimev1.TimeGrain_TIME_GRAIN_SECOND,
		unit == runtimev1.TimeGrain_TIME_GRAIN_MINUTE,
		unit == runtimev1.TimeGrain_TIME_GRAIN_HOUR:
		return fmt.Sprintf(
			"SELECT ts AS %s FROM UNNEST(GENERATE_TIMESTAMP_ARRAY(TIMESTAMP '%s', TIMESTAMP '%s', INTERVAL %d %s)) AS ts WHERE ts < TIMESTAMP '%s'",
			d.EscapeAlias(alias), startStr, endStr, n, d.ConvertToDateTruncSpecifier(unit), endStr,
		), nil, nil
	default:
		return fmt.Sprintf(
			"SELECT TIMESTAMP(d, '%s') AS %s FROM UNNEST(GENERATE_DATE_ARRAY(DATE(TIMESTAMP '%s', '%s'), DATE(TIMESTAMP '%s', '%s'), INTERVAL 1 %s)) AS d WHERE TIMESTAMP(d, '%s') < TIMESTAMP '%s'",
			tzStr, d.EscapeAlias(alias), startStr, tzStr, endStr, tzStr, d.ConvertToDateTruncSpecifier(grain), tzStr, endStr,
		), nil, nil
	}
}

func weekSpecifier(firstDayOfWeek int) string {
	switch firstDayOfWeek {
	case 2:
		return "WEEK(TUESDAY)"
	case 3:
		return "WEEK(WEDNESDAY)"
	case 4:
		return "WEEK(THURSDAY)"
	case 5:
		return "WEEK(FRIDAY)"
	case 6:
		return "WEEK(SATURDAY)"
	case 7:
		return "WEEK(SUNDAY)"
	default:
		return "WEEK(MONDAY)"
	}
}
