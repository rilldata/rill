package parser

import (
	"bytes"
	"context"
	"maps"
	"math/big"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"text/template"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/mod/modfile"
)

// TestTemplateLimits checks that templates that would take unbounded work or memory fail with an error instead.
// Without the limits, each of them exhausts the memory of the process or keeps a CPU busy for hours.
func TestTemplateLimits(t *testing.T) {
	templates := map[string]string{
		// Functions that return far more than they are given
		"repeat":             `{{ repeat 2000000000 "xxxxx" }}`,
		"repeat nested":      `{{ repeat 2000 (repeat 2000 (repeat 2000 "x")) }}`,
		"until":              `{{ until 1000000000 }}`,
		"until negative":     `{{ until -1000000000 }}`,
		"untilStep":          `{{ untilStep 0 1000000000 1 }}`,
		"untilStep overflow": `{{ untilStep 0 9223372036854775807 9223372036854775806 }}`,
		"seq":                `{{ seq 1 1000000000 }}`,
		"seq step":           `{{ seq 0 2 2000000000 }}`,
		"randAlphaNum":       `{{ randAlphaNum 1000000000 }}`,
		"randAlpha":          `{{ randAlpha 1000000000 }}`,
		"randAscii":          `{{ randAscii 1000000000 }}`,
		"randNumeric":        `{{ randNumeric 1000000000 }}`,
		"randBytes":          `{{ randBytes 1000000000 }}`,
		"indent":             `{{ indent 1000000000 "a" }}`,
		"nindent":            `{{ nindent 1000000000 "a" }}`,
		"printf width":       `{{ printf "` + strings.Repeat("%1000000d", 100) + `" ` + strings.Repeat("1 ", 100) + `}}`,
		"printf star":        `{{ printf "` + strings.Repeat("%*d", 100) + `" ` + strings.Repeat("1000000 1 ", 100) + `}}`,
		"replace":            `{{ $x := repeat 100000 "a" }}{{ replace "" $x $x }}`,
		"regexReplaceAll":    `{{ $x := repeat 100000 "a" }}{{ regexReplaceAll "" $x $x }}`,
		"wrapWith":           `{{ $x := repeat 100000 "a" }}{{ wrapWith 1 $x $x }}`,
		"join":               `{{ $x := repeat 100000 "a" }}{{ join $x (until 100000) }}`,
		"split":              `{{ split "" (repeat 10000000 "a") }}`,
		"splitList":          `{{ splitList "" (repeat 10000000 "a") }}`,
		"fromJson":           `{{ fromJson (printf "[%s{}]" (repeat 5000000 "{},")) }}`,

		// Values that grow in a loop
		"print doubling":  `{{ $x := "a" }}{{ range until 40 }}{{ $x = print $x $x }}{{ end }}{{ len $x }}`,
		"concat doubling": `{{ $x := list 1 }}{{ range until 40 }}{{ $x = concat $x $x }}{{ end }}{{ len $x }}`,
		"list sharing":    `{{ $x := list "xxxxxxxx" }}{{ range until 40 }}{{ $x = list $x $x }}{{ end }}{{ $x }}`,
		"list sharing fn": `{{ $x := list "xxxxxxxx" }}{{ range until 40 }}{{ $x = list $x $x }}{{ end }}{{ toJson $x }}`,
		"set sharing":     `{{ $x := dict "a" "xxxxxxxx" }}{{ range until 40 }}{{ $y := dict }}{{ $_ := set $y "a" $x }}{{ $_ := set $y "b" $x }}{{ $x = $y }}{{ end }}{{ $x }}`,
		"append":          `{{ $x := list }}{{ range until 10000 }}{{ $x = append $x (repeat 10000 "x") }}{{ end }}`,

		// Loops and recursion
		"range over int":   `{{ range 1000000000000 }}{{ end }}`,
		"range nested":     `{{ range until 10000 }}{{ range until 10000 }}{{ range until 10000 }}{{ end }}{{ end }}{{ end }}`,
		"range output":     `{{ range 1000000000000 }}xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx{{ end }}`,
		"range call":       `{{ range 1000000000000 }}{{ $_ := sha256sum "x" }}{{ end }}`,
		"range large call": `{{ $x := repeat 1000000 "x" }}{{ range 1000000000000 }}{{ $_ := sha256sum $x }}{{ end }}`,
		"recursion":        `{{ define "a" }}{{ if lt . 50 }}{{ template "a" (add . 1) }}{{ template "a" (add . 1) }}{{ end }}{{ end }}{{ template "a" 0 }}`,
		// Ranging over a map sorts its keys first, even if the body breaks out of the loop at once
		"range map break":      `{{ $m := split "," (repeat 300000 ",") }}{{ range 100 }}{{ range $m }}{{ break }}{{ end }}{{ end }}`,
		"range map break vars": `{{ $m := split "," (repeat 300000 ",") }}{{ range 100 }}{{ range $k, $v := $m }}{{ break }}{{ end }}{{ end }}`,

		// Methods that do work in proportion to their arguments
		"method argument":          `{{ $l := repeat 1000000 "2006" }}{{ $t := now }}{{ range 3000 }}{{ $_ := $t.Format $l }}{{ end }}`,
		"method argument piped":    `{{ $l := repeat 1000000 "2006" }}{{ range 3000 }}{{ $_ := $l | (now).Format }}{{ end }}`,
		"method argument constant": `{{ $t := now }}{{ range 3000 }}{{ $_ := $t.Format "` + strings.Repeat("2006", 1000000) + `" }}{{ end }}`,

		// Functions that do more than linear work
		"uniq":       `{{ uniq (until 1000000) }}`,
		"without":    `{{ $x := until 1000000 }}{{ without $x 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 }}`,
		"regexMatch": `{{ regexMatch "` + strings.Repeat("a{1000}", 100) + `" (repeat 1000000 "a") }}`,
		"regexFind":  `{{ regexFind "` + strings.Repeat("(a|b){1000}", 100) + `" (repeat 1000000 "a") }}`,
	}

	for name, tmpl := range templates {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			_, err := ResolveTemplate(tmpl, TemplateData{}, false)
			require.Error(t, err)
			require.Contains(t, err.Error(), "template is too expensive to evaluate")
			require.Less(t, time.Since(start), 30*time.Second)

			// Templates are also evaluated when a project is parsed.
			_, err = AnalyzeTemplate(tmpl)
			require.Error(t, err)
			require.Contains(t, err.Error(), "template is too expensive to evaluate")
		})
	}
}

// TestTemplateLimitsPrintf checks that printf is stopped before it builds a text that exceeds the limits, instead of after.
// fmt builds the whole text before printf returns, so measuring the result alone lets each of these allocate gigabytes first.
func TestTemplateLimitsPrintf(t *testing.T) {
	templates := map[string]string{
		"argument index":  `{{ printf "` + strings.Repeat("%[1]s", 300) + `" (repeat 1000000 "a") }}`,
		"width of a list": `{{ printf "%9999999d" (until 300) }}`,
		"star of a list":  `{{ printf "%*d" 1000000 (until 3000) }}`,
		"hex of a string": `{{ printf "% #x" (repeat 30000000 "a") }}`,
		"float digits":    `{{ printf "%f" (fromJson (printf "[%s1]" (repeat 400000 "1e308,"))) }}`,
	}
	for name, tmpl := range templates {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			_, err := ResolveTemplate(tmpl, TemplateData{}, false)
			runtime.ReadMemStats(&after)
			require.ErrorContains(t, err, "template is too expensive to evaluate")
			require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(200<<20))
		})
	}
}

// TestTemplateLimitsRecursion checks that a template that invokes itself without end still fails. text/template limits the depth of invocations itself.
func TestTemplateLimitsRecursion(t *testing.T) {
	_, err := ResolveTemplate(`{{ define "a" }}{{ template "a" . }}{{ end }}{{ template "a" . }}`, TemplateData{}, false)
	require.Error(t, err)
}

// TestTemplateLimitsSelfReference checks that a value that contains itself is rejected before it is printed or passed to a function.
// Without the check, printing it overflows the stack, which terminates the process.
func TestTemplateLimitsSelfReference(t *testing.T) {
	templates := []string{
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ list $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ print $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ printf "%v" $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ toString $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ toJson $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ deepCopy $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ cat "a" $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ $d | quote }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ html $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ as_sql_list $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" (list (dict "nested" $d)) }}{{ $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ with $d }}{{ . }}{{ end }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ range $d }}{{ . }}{{ end }}`,
		`{{ define "t" }}{{ . }}{{ end }}{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ template "t" $d }}`,
		`{{ $d := dict }}{{ $_ := set $d "self" $d }}{{ $e := $d }}{{ $e }}`,
		// A value that is nested deeply without containing itself
		`{{ $d := list }}{{ range until 1000 }}{{ $d = list $d }}{{ end }}{{ $d }}`,
	}

	for _, tmpl := range templates {
		_, err := ResolveTemplate(tmpl, TemplateData{}, false)
		require.Error(t, err, tmpl)
		require.Contains(t, err.Error(), "nested too deeply or contains itself", tmpl)
	}
}

// TestTemplateLimitsReasonableUse checks that the limits leave room for templates that do a reasonable amount of work.
func TestTemplateLimitsReasonableUse(t *testing.T) {
	rows := make([]map[string]any, 10_000)
	for i := range rows {
		rows[i] = map[string]any{"country": "Denmark", "city": "Copenhagen", "revenue": 12345.678, "orders": i, "time": time.Now()}
	}

	templates := map[string]string{
		"table of rows":   `{{ range $i, $row := .rows }}| {{ $row.country }} | {{ upper $row.city }} | {{ printf "%.2f" $row.revenue }} | {{ add $row.orders 1 }} | {{ $row.time | date "2006-01-02" }} |{{ "\n" }}{{ end }}`,
		"rows as json":    `{{ toJson .rows }}`,
		"rows in a call":  `{{ len (first .rows) }}{{ len (last .rows) }}{{ range $i := until 100 }}{{ (index $.rows $i).country }}{{ end }}`,
		"nested loops":    `{{ range $i := until 300 }}{{ range $j := until 300 }}{{ mul $i $j }} {{ end }}{{ end }}`,
		"dict in a loop":  `{{ $d := dict }}{{ range $i := until 1000 }}{{ $_ := set $d (toString $i) (printf "value %d" $i) }}{{ end }}{{ len $d }}`,
		"list in a loop":  `{{ $l := list }}{{ range $i := until 1000 }}{{ $l = append $l (printf "value %d" $i) }}{{ end }}{{ join "," $l }}`,
		"lookup in loop":  `{{ $d := dict }}{{ range $i := until 200 }}{{ $_ := set $d (toString $i) $i }}{{ end }}{{ range .rows }}{{ get $d "7" }}{{ hasKey $d "x" }}{{ end }}`,
		"large dict":      `{{ $d := dict }}{{ range $i, $row := .rows }}{{ $_ := set $d (toString $i) $row }}{{ end }}{{ range $i, $row := .rows }}{{ if hasKey $d (toString $i) }}{{ (get $d (toString $i)).city }}{{ end }}{{ end }}`,
		"large output":    `{{ range until 100000 }}SELECT 1 AS a, 2 AS b, 3 AS c UNION ALL{{ "\n" }}{{ end }}`,
		"large value":     `{{ $x := repeat 1000000 "x" }}{{ sha256sum $x }}{{ len (upper $x) }}`,
		"sequence":        `{{ range $i := until 100000 }}{{ end }}{{ seq 1 10000 | len }}`,
		"regex":           `{{ range .rows }}{{ regexReplaceAll "[aeiou]+" .city "_" }}{{ regexMatch "^[A-Z][a-z]+$" .country }}{{ end }}`,
		"uniq and sort":   `{{ $l := list }}{{ range $i := until 1000 }}{{ $l = append $l (toString (mod $i 10)) }}{{ end }}{{ $l | uniq | sortAlpha | join "," }}`,
		"recursion":       `{{ define "a" }}{{ if lt . 1000 }}{{ template "a" (add . 1) }}{{ end }}{{ end }}{{ template "a" 0 }}`,
		"printf padding":  `{{ range until 1000 }}{{ printf "%-40s|%10d|%08.3f" "name" 42 3.14159 }}{{ end }}`,
		"printf indexes":  `{{ range .rows }}{{ printf "%[1]s, %[1]s (%[2]v)" .city .orders }}{{ end }}`,
		"printf a list":   `{{ printf "%v" (until 100000) }}{{ printf "%s" (repeat 10000000 "x") | len }}`,
		"args as strings": `{{ range $i, $row := .rows }}{{ if has $row.country (list "Denmark" "Sweden" "Norway") }}x{{ end }}{{ end }}`,
	}

	for name, tmpl := range templates {
		t.Run(name, func(t *testing.T) {
			_, err := ResolveTemplate(tmpl, TemplateData{ExtraProps: map[string]any{"rows": rows}}, false)
			require.NoError(t, err)
		})
	}
}

// TestTemplateLimitsKeepOutput checks that limiting a template doesn't change what it resolves to,
// by comparing the output with that of the same template when it is executed without the limits.
func TestTemplateLimitsKeepOutput(t *testing.T) {
	user := map[string]any{
		"name":   "Jane",
		"admin":  true,
		"groups": []any{"a", "b", "c"},
		"nil":    nil,
		"nested": map[string]any{"list": []any{1, 2.5, "x", nil, map[string]any{"k": "v"}}},
		"time":   time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		"big":    big.NewInt(123456789),
		"err":    func() error { return nil }(),
	}
	templates := []string{
		``,
		`plain text`,
		`{{ .user.name }} {{ .user.admin }} {{ .user.groups }} {{ .user.nested }} {{ .user.time }} {{ .user.big }}`,
		`{{ .user.missing }} {{ .user.nil }} {{ .user.nested.missing }} {{ .missing }} {{ .user.err }}`,
		`{{ configure "a" "b" }}{{ dependency "x" }}`,
		`{{ nil }}`,
		`{{ "a" }}{{ 1 }}{{ 1.5 }}{{ true }}{{ 'x' }}{{ 0x10 }}`,
		`{{ . }}`,
		`{{ $ }}`,
		`{{ $x := .user.name }}{{ $x }}{{ $x = "y" }}{{ $x }}`,
		`{{ if .user.admin }}yes{{ else }}no{{ end }}{{ if .user.missing }}yes{{ else if .user.name }}maybe{{ else }}no{{ end }}`,
		`{{ with .user.nested }}{{ .list }}{{ else }}none{{ end }}{{ with .user.missing }}{{ . }}{{ else }}none{{ end }}`,
		`{{ with $x := .user.name }}{{ $x }}{{ . }}{{ end }}`,
		`{{ range .user.groups }}{{ . }},{{ end }}{{ range $i, $g := .user.groups }}{{ $i }}={{ $g }};{{ end }}`,
		`{{ range .user.missing }}{{ . }}{{ else }}empty{{ end }}{{ range 3 }}{{ . }}{{ end }}`,
		`{{ range $i := until 5 }}{{ if eq $i 1 }}{{ continue }}{{ end }}{{ if eq $i 3 }}{{ break }}{{ end }}{{ $i }}{{ end }}`,
		`{{ range $k, $v := .user.nested }}{{ $k }}:{{ $v }}{{ end }}`,
		`{{ range $v := dict "b" 2 "a" 1 }}{{ $v }}{{ end }}{{ range $k, $v := dict "b" 2 "a" 1 }}{{ $k }}={{ $v }}{{ end }}{{ range dict }}x{{ else }}empty{{ end }}`,
		`{{ range $k, $v := split "," "a,b,c" }}{{ $k }}={{ $v }}{{ if eq $v "b" }}{{ break }}{{ end }}{{ end }}{{ range $i, $v := 3 }}{{ end }}`,
		`{{ range $i := until 3 }}{{ range $j := until 2 }}{{ $i }}{{ $j }} {{ end }}{{ end }}`,
		`{{ define "t" }}[{{ . }}]{{ end }}{{ template "t" .user.name }}{{ template "t" }}{{ template "t" .user.groups }}`,
		`{{ block "b" .user.name }}<{{ . }}>{{ end }}`,
		`{{ define "r" }}{{ if gt . 0 }}{{ . }}{{ template "r" (sub . 1) }}{{ end }}{{ end }}{{ template "r" 5 }}`,
		`a {{- " b " -}} c {{/* comment */}} d`,
		`{{ .user.name | upper | printf "%s!" | quote }}`,
		`{{ print 1 "a" 2 }}{{ println "x" }}{{ printf "%05d|%-5s|%5.2f|%v|%q" 42 "ab" 3.14159 .user.groups "q" }}`,
		`{{ printf "%[2]s %[1]s %*d %.*f %[9]d %[1]2d %!" "a" "b" 3 4 2 3.14159 }}{{ printf "%s" "a" "extra" 1 }}{{ printf "%#v %x %w" .user.nested "hi" .user.time }}`,
		`{{ html "<a>" }}{{ js "'x'" }}{{ urlquery "a b" }}{{ len .user.groups }}{{ index .user.groups 1 }}{{ slice .user.groups 1 2 }}`,
		`{{ and .user.admin .user.name }}{{ or .user.missing "d" }}{{ not .user.admin }}{{ eq .user.name "Jane" }}{{ ne 1 2 }}{{ lt 1 2 }}`,
		`{{ list 1 2 3 }}{{ dict "a" 1 }}{{ until 3 }}{{ seq 3 }}{{ repeat 3 "ab" }}{{ default "d" .user.missing }}{{ ternary "y" "n" .user.admin }}`,
		`{{ $d := dict "a" 1 }}{{ $_ := set $d "b" 2 }}{{ keys $d | sortAlpha }}{{ get $d "b" }}{{ $d }}{{ unset $d "a" }}`,
		`{{ toJson .user.nested }}{{ fromJson "[1,2]" }}{{ .user.groups | join "-" }}{{ splitList "," "a,b" }}{{ split "," "a,b" }}`,
		`{{ .user.time.Year }}{{ .user.time.Format "2006-01-02" }}{{ (.user.time.AddDate 0 0 1).Day }}{{ .user.time | date "15:04" }}`,
		`{{ $l := "2006" }}{{ .user.time.Format $l }}{{ $l | .user.time.Format }}{{ .user.time.Format .user.name }}{{ .user.time.After .user.time }}`,
		`{{ .user.time.Format .user.missing }}{{ .user.time.Add .user.name }}{{ "x" | .user.name.Format }}`,
		`{{ .user.big.BitLen }}{{ .user.big.String }}{{ printf "%d" .user.big }}`,
		`{{ (index .user.nested.list 4).k }}{{ (.user.groups | first) }}{{ .user.nested.list | last }}`,
		`{{ as_sql_list .user.groups }}{{ as_sql_string .user.name }}{{ as_sql_identifier .user.name }}`,
		`{{ regexReplaceAll "a+" "caaat" "o" }}{{ regexMatch "^J" .user.name }}{{ regexFindAll "[a-z]" "abc" 2 }}{{ replace "a" "bb" "banana" }}`,
		`{{ indent 2 "a\nb" }}{{ nindent 2 "a" }}{{ wrapWith 3 "|" "abcdefgh" }}{{ uniq (list 1 1 2) }}{{ without (list 1 2 3) 2 }}`,
		`{{ $l := list }}{{ range $i := until 5 }}{{ $l = append $l $i }}{{ end }}{{ $l }}{{ len $l }}`,
		`{{ fail "stop" }}`,
		`{{ .user.name.missing }}`,
		`{{ index .user.groups 10 }}`,
		`{{ template "undefined" }}`,
	}

	for _, opt := range []string{"missingkey=default", "missingkey=error"} {
		for _, tmpl := range templates {
			funcMap := newFuncMap("", nil, nil)
			funcMap["configure"] = func(parts ...string) error { return nil }
			funcMap["dependency"] = func(parts ...string) error { return nil }
			data := map[string]any{"user": user}

			// Execute the template as is
			want := new(bytes.Buffer)
			tt, err := template.New("").Funcs(funcMap).Option(opt).Parse(tmpl)
			require.NoError(t, err, tmpl)
			wantErr := tt.Execute(want, data)

			// Execute it with the limits
			got := new(bytes.Buffer)
			tt, err = template.New("").Funcs(funcMap).Option(opt).Parse(tmpl)
			require.NoError(t, err, tmpl)
			limits, err := limitTemplate(tt, funcMap, nil, newTemplateBudget())
			require.NoError(t, err, tmpl)
			gotErr := limits.execute(t.Context(), tt, got, data)

			require.Equal(t, want.String(), got.String(), tmpl)
			require.Equal(t, wantErr == nil, gotErr == nil, "template %q: want error %v, got %v", tmpl, wantErr, gotErr)
		}
	}
}

// TestTemplateLimitsBudgets checks that the budgets are spent as documented.
func TestTemplateLimitsBudgets(t *testing.T) {
	run := func(tmpl string) *templateLimits {
		funcMap := newFuncMap("", nil, nil)
		tt, err := template.New("").Funcs(funcMap).Parse(tmpl)
		require.NoError(t, err)
		limits, err := limitTemplate(tt, funcMap, nil, newTemplateBudget())
		require.NoError(t, err)
		require.NoError(t, limits.execute(t.Context(), tt, new(bytes.Buffer), nil))
		return limits
	}
	spentSteps := func(tmpl string) int64 { return templateMaxSteps - run(tmpl).budget.steps }
	spentBytes := func(tmpl string) int64 { return templateMaxBytes - run(tmpl).bytes }

	// The output spends bytes
	require.Equal(t, int64(5), spentBytes(`hello`))
	require.Equal(t, int64(10), spentBytes(`{{ range 10 }}x{{ end }}`))

	// The values that functions return spend bytes
	require.Greater(t, spentBytes(`{{ $x := repeat 1000 "x" }}`), int64(1000))
	require.Less(t, spentBytes(`{{ $x := repeat 1000 "x" }}`), int64(1100))
	require.Greater(t, spentBytes(`{{ $x := until 1000 }}`), int64(8000))

	// A function that returns one of its arguments doesn't spend bytes for it again
	require.Equal(t,
		spentBytes(`{{ $d := dict "k" (repeat 1000 "x") }}`),
		spentBytes(`{{ $d := dict "k" (repeat 1000 "x") }}{{ $_ := set $d "a" "b" }}{{ $_ := set $d "c" "d" }}`),
	)

	// Loop iterations spend steps, and more if the loop body is larger
	empty := spentSteps(`{{ range 1000 }}{{ end }}`)
	require.GreaterOrEqual(t, empty, int64(1000*templateLoopSteps))
	require.Greater(t, spentSteps(`{{ range 1000 }}{{ if true }}{{ end }}{{ if true }}{{ end }}{{ end }}`), empty+2000)

	// Function calls spend steps, and more if their arguments are larger
	small := spentSteps(`{{ $x := repeat 10 "x" }}{{ range 100 }}{{ $_ := len (upper $x) }}{{ end }}`)
	large := spentSteps(`{{ $x := repeat 100000 "x" }}{{ range 100 }}{{ $_ := len (upper $x) }}{{ end }}`)
	require.Greater(t, small, int64(100*templateCallSteps))
	require.Greater(t, large, small+100*2*100000/templateBytesPerStep-100)

	// Ranging over a map spends steps for sorting its keys, before the first iteration
	listRange := spentSteps(`{{ $l := splitList "," (repeat 1000 ",") }}{{ range $l }}{{ break }}{{ end }}`)
	require.Greater(t, spentSteps(`{{ $m := split "," (repeat 1000 ",") }}{{ range $m }}{{ break }}{{ end }}`), listRange+1001*10)
	require.Greater(t, spentSteps(`{{ $m := split "," (repeat 1000 ",") }}{{ range $k, $v := $m }}{{ break }}{{ end }}`), listRange+1001*10)

	// Method calls spend steps for the size of their arguments, whether they are passed directly, through a pipeline or as a constant
	smallArg := spentSteps(`{{ $t := now }}{{ $l := repeat 10 "2006" }}{{ range 100 }}{{ $_ := $t.Format $l }}{{ end }}`)
	largeArg := 100 * 400000 / templateBytesPerStep
	require.Greater(t, spentSteps(`{{ $t := now }}{{ $l := repeat 100000 "2006" }}{{ range 100 }}{{ $_ := $t.Format $l }}{{ end }}`), smallArg+int64(largeArg))
	require.Greater(t, spentSteps(`{{ $t := now }}{{ $l := repeat 100000 "2006" }}{{ range 100 }}{{ $_ := $l | $t.Format }}{{ end }}`), smallArg+int64(largeArg))
	require.Greater(t, spentSteps(`{{ $t := now }}{{ range 100 }}{{ $_ := $t.Format "`+strings.Repeat("2006", 100000)+`" }}{{ end }}`), smallArg+int64(largeArg))

	// Functions that load a time zone spend steps for it
	require.Greater(t, spentSteps(`{{ range 100 }}{{ $_ := dateInZone "2006" now "America/New_York" }}{{ end }}`), int64(100*templateZoneSteps))
	require.Greater(t, spentSteps(`{{ range 100 }}{{ $_ := date_in_zone "2006" now "UTC" }}{{ end }}`), int64(100*templateZoneSteps))
	require.Greater(t, spentSteps(`{{ range 100 }}{{ $_ := htmlDateInZone now "UTC" }}{{ end }}`), int64(100*templateZoneSteps))
	_, err := ResolveTemplate(`{{ range until 1000000 }}{{ $_ := dateInZone "2006" now "America/New_York" }}{{ end }}`, TemplateData{}, false)
	require.ErrorIs(t, err, errTemplateSteps)
}

// TestTemplateLimitsTime checks that an evaluation fails when it takes longer than the time limit, even if it stays within the budgets,
// which stops templates that find work that the step budget doesn't measure.
func TestTemplateLimitsTime(t *testing.T) {
	wait := template.FuncMap{"wait": func() string {
		time.Sleep(20 * time.Millisecond)
		return ""
	}}
	run := func(tmpl string, limit time.Duration, callerFuncs template.FuncMap) error {
		funcMap := newFuncMap("", nil, nil)
		maps.Copy(funcMap, wait)
		tt, err := template.New("").Funcs(funcMap).Parse(tmpl)
		require.NoError(t, err)
		limits, err := limitTemplate(tt, funcMap, callerFuncs, &templateBudget{steps: templateMaxSteps, timeLeft: limit})
		require.NoError(t, err)
		return limits.execute(t.Context(), tt, new(bytes.Buffer), nil)
	}

	// A loop that takes about 20 ms and is well within the step budget
	loop := `{{ range 100000 }}{{ end }}`
	require.NoError(t, run(loop, time.Minute, nil))
	require.ErrorIs(t, run(loop, time.Millisecond, nil), errTemplateTime)

	// The time spent in the functions that the caller adds doesn't count, since they wait for queries that the caller bounds
	require.NoError(t, run(`{{ range 5 }}{{ wait }}{{ end }}`, 50*time.Millisecond, wait))
	require.ErrorIs(t, run(`{{ range 5 }}{{ wait }}{{ end }}`, 50*time.Millisecond, nil), errTemplateTime)
}

// TestTemplateLimitsTimeExtraFuncs checks that ResolveTemplate doesn't count the time spent in the functions that the caller adds,
// such as the text resolver's metrics_sql, toward the time limit.
func TestTemplateLimitsTimeExtraFuncs(t *testing.T) {
	t.Parallel()
	data := TemplateData{ExtraFuncs: map[string]any{"query": func() string {
		time.Sleep(templateMaxDuration + 100*time.Millisecond)
		return "ok"
	}}}
	res, err := ResolveTemplate(`{{ query }}`, data, false)
	require.NoError(t, err)
	require.Equal(t, "ok", res)
}

// TestTemplateLimitsSharedBudget checks that the templates that a template's functions resolve with its context share its budget of steps and time,
// so calling such a function in a loop doesn't multiply the budget. The text resolver's metrics_sql is such a function: the metrics_sql resolver resolves its SQL as a template.
func TestTemplateLimitsSharedBudget(t *testing.T) {
	resolve := func(ctx context.Context, tmpl, nested string, wait time.Duration) error {
		data := TemplateData{ExtraFuncs: map[string]any{"nested": func() (string, error) {
			time.Sleep(wait) // Like a query
			return ResolveTemplateContext(ctx, nested, TemplateData{}, false)
		}}}
		_, err := ResolveTemplateContext(ctx, tmpl, data, false)
		return err
	}

	// Each nested template spends about a fifth of the step budget
	loop := `{{ range 6 }}{{ nested }}{{ end }}`
	nested := `{{ range 400000 }}{{ end }}`
	require.NoError(t, resolve(t.Context(), loop, nested, 0))
	require.ErrorIs(t, resolve(WithTemplateBudget(t.Context()), loop, nested, 0), errTemplateSteps)

	// The time of the nested templates counts toward the shared time limit, but the time waiting for the function otherwise doesn't
	withTimeLimit := func(limit time.Duration) context.Context {
		return context.WithValue(t.Context(), templateBudgetKey{}, &templateBudget{steps: templateMaxSteps, timeLeft: limit})
	}
	require.ErrorIs(t, resolve(withTimeLimit(100*time.Millisecond), `{{ range 15 }}{{ nested }}{{ end }}`, `{{ range 100000 }}{{ end }}`, 0), errTemplateTime)
	require.NoError(t, resolve(withTimeLimit(100*time.Millisecond), `{{ range 10 }}{{ nested }}{{ end }}`, `x`, 20*time.Millisecond))
}

// TestTemplateLimitsContext checks that an evaluation stops when its context is done, even if it is within its budgets.
func TestTemplateLimitsContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := ResolveTemplateContext(ctx, `{{ range 1500000 }}{{ end }}`, TemplateData{}, false)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), 200*time.Millisecond)

	// Without a deadline, the same template resolves
	_, err = ResolveTemplateContext(t.Context(), `{{ range 1500000 }}{{ end }}`, TemplateData{}, false)
	require.NoError(t, err)
}

// TestTemplateFuncCosts checks that each entry in templateFuncCosts takes the arguments of the function it describes,
// which limitFunc relies on when it calls the entry.
func TestTemplateFuncCosts(t *testing.T) {
	funcMap := newFuncMap("", nil, nil)
	for name, cost := range templateFuncCosts {
		fn, ok := funcMap[name]
		if !ok {
			fn, ok = templateBuiltins[name]
		}
		require.True(t, ok, "there is no template function named %q", name)

		ft, ct := reflect.TypeOf(fn), reflect.TypeOf(cost)
		require.Equal(t, ft.NumIn(), ct.NumIn(), name)
		require.Equal(t, ft.IsVariadic(), ct.IsVariadic(), name)
		for i := range ft.NumIn() {
			require.Equal(t, ft.In(i), ct.In(i), name)
		}
		require.Equal(t, 2, ct.NumOut(), name)
		require.Equal(t, reflect.Int64, ct.Out(0).Kind(), name)
		require.Equal(t, reflect.Int64, ct.Out(1).Kind(), name)
	}

	// Each entry in templateAccessFuncs names a function and positions of its arguments that it doesn't measure.
	for name, positions := range templateAccessFuncs {
		fn, ok := funcMap[name]
		require.True(t, ok, "there is no template function named %q", name)
		ft := reflect.TypeOf(fn)
		require.False(t, ft.IsVariadic(), name)
		for _, i := range positions {
			require.Less(t, i, ft.NumIn(), name)
		}
		_, hasCost := templateFuncCosts[name]
		require.False(t, hasCost, name)
	}
}

// TestTemplateSprigVersion fails when Sprig is upgraded, since a new version can add functions that templates can call.
// Check each new function: give it a cost in templateFuncCosts if its output or its work can be much larger than its arguments,
// or remove it if it can't be limited (see TestTemplateFuncsRemoved). Then update the version here.
func TestTemplateSprigVersion(t *testing.T) {
	data, err := os.ReadFile("../../go.mod")
	require.NoError(t, err)
	f, err := modfile.Parse("go.mod", data, nil)
	require.NoError(t, err)
	i := slices.IndexFunc(f.Require, func(r *modfile.Require) bool { return r.Mod.Path == "github.com/Masterminds/sprig/v3" })
	require.NotEqual(t, -1, i)
	require.Equal(t, "v3.3.0", f.Require[i].Mod.Version)
}

// TestTemplateFuncsRemoved checks that the functions that can't be limited are not available.
func TestTemplateFuncsRemoved(t *testing.T) {
	templates := []string{
		`{{ env "HOME" }}`,
		`{{ expandenv "$HOME" }}`,
		`{{ getHostByName "localhost" }}`,
		`{{ genPrivateKey "rsa" }}`,
		`{{ genCA "ca" 365 }}`,
		`{{ genSelfSignedCert "a" nil nil 365 }}`,
		`{{ genSignedCert "a" nil nil 365 (genCA "ca" 365) }}`,
		`{{ buildCustomCert "a" "b" }}`,
		`{{ derivePassword 1 "long" "password" "user" "example.com" }}`,
		`{{ bcrypt "password" }}`,
		`{{ htpasswd "user" "password" }}`,
	}
	for _, tmpl := range templates {
		// The parse-time "env" function is Rill's own, which only reads project variables.
		if !strings.Contains(tmpl, `env "HOME"`) {
			_, err := AnalyzeTemplate(tmpl)
			require.ErrorContains(t, err, "not defined", tmpl)
		}
		_, err := ResolveTemplate(tmpl, TemplateData{}, false)
		require.Error(t, err, tmpl)
	}
}

// TestTemplateMethodCalls checks that templates can only call methods with arguments on times and durations.
// The big integers that some drivers return, for example, have methods that take unbounded time and memory for small arguments.
func TestTemplateMethodCalls(t *testing.T) {
	data := TemplateData{ExtraProps: map[string]any{
		"time": time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC),
		"rows": []map[string]any{{"total": big.NewInt(7)}},
	}}

	allowed := map[string]string{
		`{{ .time.Format "2006-01-02" }}`:                  "2024-01-02",
		`{{ (.time.AddDate 0 1 0).Format "2006-01-02" }}`:  "2024-02-02",
		`{{ .time.Year }}`:                                 "2024",
		`{{ (.time.Add 3600000000000).Hour }}`:             "4",
		`{{ .time.After .time }}`:                          "false",
		`{{ (index .rows 0).total.BitLen }}`:               "3",
		`{{ (index .rows 0).total.String }}`:               "7",
		`{{ $t := .time }}{{ $t.Format "15:04" }}`:         "03:04",
		`{{ with .time }}{{ .Format "15:04" }}{{ end }}`:   "03:04",
		`{{ (now).Format "2006" | len }}`:                  "4",
		`{{ range .rows }}{{ .total }}{{ end }}`:           "7",
		`{{ printf "%s" ((index .rows 0).total.String) }}`: "7",
		`{{ "2006" | .time.Format }}`:                      "2024",
		`{{ with .time }}{{ "15:04" | .Format }}{{ end }}`: "03:04",
		// Arguments that aren't constants are passed through the instrumentation, which must keep their types
		`{{ $l := "2006" }}{{ .time.Format $l }}{{ $l | .time.Format }}`:                  "20242024",
		`{{ $d := .time.Sub (.time.AddDate 0 0 -1) }}{{ (.time.Add $d).Day }}`:            "3",
		`{{ (.time.In .time.Location).Hour }}{{ .time.Equal (.time.In .time.Location) }}`: "3true",
		`{{ .time.Before (now) }}{{ $u := .time }}{{ $u | .time.After }}`:                 "truefalse",
		// Any method of a time or duration can be called
		`{{ (.time.Truncate 86400000000000).Hour }}{{ (.time.Round 3600000000000).Hour }}{{ .time.Compare .time }}`:         "030",
		`{{ $d := .time.Sub (.time.AddDate 0 0 -1) }}{{ $d.Round 60000000000 }}{{ print (.time.AppendFormat nil "2006") }}`: "24h0m0s[50 48 50 52]",
	}
	for tmpl, want := range allowed {
		got, err := ResolveTemplate(tmpl, data, false)
		require.NoError(t, err, tmpl)
		require.Equal(t, want, got, tmpl)
	}

	rejected := []string{
		`{{ $v := (index .rows 0).total }}{{ ($v.Lsh $v 8000000000).BitLen }}`,
		`{{ ((index .rows 0).total.MulRange 1 100000000).BitLen }}`,
		`{{ with (index .rows 0).total }}{{ .Exp . . nil }}{{ end }}`,
		`{{ range .rows }}{{ .total.SetBit .total 8000000000 1 }}{{ end }}`,
		`{{ $v := (index .rows 0).total }}{{ range 100 }}{{ $_ := $v.Add $v $v }}{{ end }}{{ $v.BitLen }}`,
		`{{ $m := dict "a" 1 }}{{ $m.a 1 }}`,
		`{{ define "t" }}{{ .total.Lsh .total 8000000000 }}{{ end }}{{ template "t" (index .rows 0) }}`,
		// A pipeline passes its value as the last argument of the next command, so these call methods with an argument too.
		`{{ with (index .rows 0).total }}{{ 300000000 | .ProbablyPrime }}{{ end }}`,
		`{{ $v := (index .rows 0).total }}{{ 300000000 | $v.ProbablyPrime }}`,
		`{{ $v := (index .rows 0).total }}{{ $_ := 1000000007 | int64 | $v.SetInt64 }}`,
		`{{ 300000000 | (index .rows 0).total.ProbablyPrime }}`,
		`{{ range .rows }}{{ 1 | print | len | .total.ProbablyPrime }}{{ end }}`,
		`{{ if 3 | (index .rows 0).total.ProbablyPrime }}{{ end }}`,
	}
	for _, tmpl := range rejected {
		_, err := ResolveTemplate(tmpl, data, false)
		require.ErrorContains(t, err, "with arguments, which is not supported", tmpl)
	}
}

// TestAnalyzeTemplateLimits checks that limiting a template doesn't change the metadata extracted from it.
func TestAnalyzeTemplateLimits(t *testing.T) {
	meta, err := AnalyzeTemplate(`SELECT * FROM {{ ref "foo" }} WHERE a = '{{ .env.a }}' AND b = {{ .env.b }} {{ if dev }} LIMIT 10 {{ end }}`)
	require.NoError(t, err)
	require.True(t, meta.UsesTemplating)
	require.ElementsMatch(t, []string{"env.a", "env.b"}, meta.Variables)
	require.Equal(t, []ResourceName{{Name: "foo"}}, meta.Refs)
	require.Equal(t, `SELECT * FROM <no value> WHERE a = '<no value>' AND b = <no value> `, meta.ResolvedWithPlaceholders)

	meta, err = AnalyzeTemplate(`SELECT 1`)
	require.NoError(t, err)
	require.False(t, meta.UsesTemplating)
	require.Empty(t, meta.Variables)
	require.Equal(t, `SELECT 1`, meta.ResolvedWithPlaceholders)

	meta, err = AnalyzeTemplate(``)
	require.NoError(t, err)
	require.False(t, meta.UsesTemplating)
}
