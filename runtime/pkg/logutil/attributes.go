package logutil

import (
	"strings"

	"github.com/rilldata/rill/runtime/pkg/sqlstring"
	"go.opentelemetry.io/otel/attribute"
)

// RedactAttributes returns attrs with credentials masked in their string values, as RedactSecrets does.
// The whole value is masked for a key whose last segment is a credential name, as in args.password.
// It copies attrs before changing them, since the caller may not own the slice.
func RedactAttributes(attrs []attribute.KeyValue) []attribute.KeyValue {
	var res []attribute.KeyValue
	for i, a := range attrs {
		var v attribute.Value
		changed := false
		switch a.Value.Type() {
		case attribute.STRING:
			s := a.Value.AsString()
			if r := RedactField(string(a.Key), s); r != s {
				v = attribute.StringValue(r)
				changed = true
			}
		case attribute.STRINGSLICE:
			ss := a.Value.AsStringSlice()
			for j, s := range ss {
				if r := RedactField(string(a.Key), s); r != s {
					ss[j] = r
					changed = true
				}
			}
			v = attribute.StringSliceValue(ss)
		}
		if !changed {
			continue
		}
		if res == nil {
			res = make([]attribute.KeyValue, len(attrs))
			copy(res, attrs)
		}
		res[i] = attribute.KeyValue{Key: a.Key, Value: v}
	}
	if res == nil {
		return attrs
	}
	return res
}

// RedactField masks credentials in the string value of a field, as RedactAttributes does for an attribute.
func RedactField(key, val string) string {
	name := key
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	if val != "" && sqlstring.IsCredentialName(name) {
		return "***"
	}
	return RedactSecrets(val)
}
