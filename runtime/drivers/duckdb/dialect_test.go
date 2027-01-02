package duckdb

import (
	"database/sql"
	"testing"
	"time"

	runtimev1 "github.com/rilldata/rill/proto/gen/rill/runtime/v1"
	"github.com/rilldata/rill/runtime/pkg/timeutil"
	"github.com/stretchr/testify/require"
)

func TestDateTruncFiscalQuarter(t *testing.T) {
	db, err := sql.Open("duckdb", "?timezone=UTC")
	require.NoError(t, err)
	defer db.Close()

	// October in UTC, still September in New York.
	ts := time.Date(2023, 10, 1, 0, 20, 0, 0, time.UTC)
	dim := &runtimev1.MetricsViewSpec_Dimension{Column: "ts"}
	for _, zone := range []string{"UTC", "America/New_York"} {
		loc, err := time.LoadLocation(zone)
		require.NoError(t, err)
		for month := 1; month <= 12; month++ {
			expr, err := DialectDuckDB.DateTruncExpr(dim, runtimev1.TimeGrain_TIME_GRAIN_QUARTER, zone, 1, month)
			require.NoError(t, err)
			var got time.Time
			err = db.QueryRow("SELECT "+expr+" FROM (SELECT ?::TIMESTAMPTZ AS ts)", ts).Scan(&got)
			require.NoError(t, err)
			want := timeutil.TruncateTime(ts, timeutil.TimeGrainQuarter, loc, 1, month)
			require.Equal(t, want, got.UTC(), "zone %s, first month %d", zone, month)
		}
	}
}
