package druid_test

import (
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/drivers/druid"
	"github.com/stretchr/testify/require"
)

// TestDateTruncExprMultiples pins the SQL for multiples.
// The metrics_time_grains_druid resolver tests run it against a Druid cluster across a DST change.
func TestDateTruncExprMultiples(t *testing.T) {
	dim := &runtimev1.MetricsViewSpec_Dimension{Column: "__time"}

	expr, err := druid.DialectDruid.DateTruncExpr(dim, runtimev1.TimeGrain_TIME_GRAIN_10_MINUTE, "America/New_York", 1, 1)
	require.NoError(t, err)
	require.Equal(t, `time_floor("__time", 'PT10M', null, 'America/New_York')`, expr)

	expr, err = druid.DialectDruid.DateTruncExpr(dim, runtimev1.TimeGrain_TIME_GRAIN_6_HOUR, "", 1, 1)
	require.NoError(t, err)
	require.Equal(t, `time_floor("__time", 'PT6H')`, expr)

	// Hour multiples with a time zone are built from local midnight, not from time_floor's absolute-hour origin.
	expr, err = druid.DialectDruid.DateTruncExpr(dim, runtimev1.TimeGrain_TIME_GRAIN_6_HOUR, "America/New_York", 1, 1)
	require.NoError(t, err)
	hour := `time_extract("__time", 'HOUR', 'America/New_York')`
	bucketHour := "(" + hour + " - mod(" + hour + ", 6))"
	bucketMinute := "(" + bucketHour + " * 60)"
	minuteOfDay := func(t string) string {
		return "(time_extract(" + t + ", 'HOUR', 'America/New_York') * 60 + time_extract(" + t + ", 'MINUTE', 'America/New_York'))"
	}
	fromMidnight := `time_shift(time_floor("__time", 'P1D', null, 'America/New_York'), 'PT1H', ` + bucketHour + `, 'America/New_York')`
	fromHour := `time_shift(time_floor("__time", 'PT1H', null, 'America/New_York'), 'PT1H', -mod(` + hour + `, 6), 'America/New_York')`
	pastGap := "time_shift(" + fromHour + ", 'PT1M', mod(" + bucketMinute + " - " + minuteOfDay(fromHour) + " + 1440, 1440), 'America/New_York')"
	require.Equal(t, "CASE WHEN "+minuteOfDay(fromMidnight)+" = "+bucketMinute+" THEN "+fromMidnight+
		" WHEN "+minuteOfDay(fromHour)+" = "+bucketMinute+" THEN "+fromHour+
		" ELSE "+pastGap+" END", expr)
}

// The time range and grain of the time spine come from the query.
func TestSelectTimeRangeBinsLimit(t *testing.T) {
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

	_, args, err := druid.DialectDruid.SelectTimeRangeBins(start, start.Add(24*time.Hour), runtimev1.TimeGrain_TIME_GRAIN_HOUR, "t", time.UTC, 1, 1)
	require.NoError(t, err)
	require.Len(t, args, 24)

	_, _, err = druid.DialectDruid.SelectTimeRangeBins(start, start.AddDate(1, 0, 0), runtimev1.TimeGrain_TIME_GRAIN_MILLISECOND, "t", time.UTC, 1, 1)
	require.ErrorContains(t, err, "more than")
	_, _, err = druid.DialectDruid.SelectTimeRangeBins(start, start.Add(time.Hour), runtimev1.TimeGrain_TIME_GRAIN_UNSPECIFIED, "t", time.UTC, 1, 1)
	require.ErrorContains(t, err, "more than")
}
