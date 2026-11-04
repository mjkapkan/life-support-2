package firestore

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestValuesRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 3, 15, 4, 5, 0, time.UTC)
	in := map[string]any{
		"s": "tekstas", "b": true, "i": int64(42), "f": 21.5, "t": at, "n": nil,
		"a": []any{"x", int64(1)},
		"m": map[string]any{"ok": false, "error": ""},
	}
	b, err := json.Marshal(encodeFields(in))
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]map[string]any // as it comes back from the service
	if err := json.Unmarshal(b, &wire); err != nil {
		t.Fatal(err)
	}
	if out := decodeFields(wire); !reflect.DeepEqual(out, in) {
		t.Fatalf("round trip:\n got %#v\nwant %#v", out, in)
	}
}

func TestFieldPath(t *testing.T) {
	for want, names := range map[string][]string{
		"results.c1":        {"results", "c1"},
		"commands.`a-b`":    {"commands", "a-b"},
		"x.`back\\`tick`":   {"x", "back`tick"},
		"`2026-11-03`.rows": {"2026-11-03", "rows"},
	} {
		if got := FieldPath(names...); got != want {
			t.Errorf("FieldPath(%q) = %s, want %s", names, got, want)
		}
	}
}
