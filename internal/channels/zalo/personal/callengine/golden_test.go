package callengine

// Shared helpers for the golden tests. The golden files under testdata/ are
// produced by the ORIGINAL JavaScript (see testdata/gen/README.md) and
// embedded here, so the tests prove byte-for-byte equivalence with zca-js.

import (
	"embed"
	"encoding/hex"
	"encoding/json"
	"math"
	"testing"
)

//go:embed testdata/*.json
var goldenFS embed.FS

func loadGolden(t *testing.T, name string) *JSONObject {
	t.Helper()
	raw, err := goldenFS.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("read golden %s: %v", name, err)
	}
	obj, err := ParseJSONObject(raw)
	if err != nil {
		t.Fatalf("parse golden %s: %v", name, err)
	}
	return obj
}

// gArr returns o[key] as an array.
func gArr(t *testing.T, o any, key string) []any {
	t.Helper()
	arr, ok := jsGet(o, key).([]any)
	if !ok {
		t.Fatalf("golden key %q is not an array", key)
	}
	return arr
}

func gObj(o any, key string) *JSONObject {
	obj, _ := jsGet(o, key).(*JSONObject)
	return obj
}

func gStr(o any, key string) string {
	s, _ := jsGet(o, key).(string)
	return s
}

func gHas(o any, key string) bool { return !jsIsUndefined(jsGet(o, key)) }

func gBool(o any, key string) bool { return jsTruthy(jsGet(o, key)) }

func gU32(o any, key string) uint32 {
	v := jsGet(o, key)
	if jsIsUndefined(v) {
		return 0
	}
	return jsToUint32(jsToNumber(v))
}

func gInt(o any, key string) int { return jsToInt(jsToNumber(jsCoalesce(jsGet(o, key), 0))) }

func gU32Ptr(o any, key string) *uint32 {
	if !gHas(o, key) {
		return nil
	}
	return Ptr(gU32(o, key))
}

func gU8Ptr(o any, key string) *uint8 {
	if !gHas(o, key) {
		return nil
	}
	return Ptr(uint8(gU32(o, key)))
}

func gIntPtr(o any, key string) *int {
	if !gHas(o, key) {
		return nil
	}
	return Ptr(gInt(o, key))
}

func gBoolPtr(o any, key string) *bool {
	if !gHas(o, key) {
		return nil
	}
	return Ptr(gBool(o, key))
}

// gBytes decodes a Buffer written by the generator ({"$hex": "..."}) or a
// plain string (UTF-8 bytes). present is false when the key is absent.
func gBytes(t *testing.T, o any, key string) (b []byte, present bool) {
	t.Helper()
	v := jsGet(o, key)
	if jsIsUndefined(v) {
		return nil, false
	}
	return gBytesOf(t, v), true
}

func gBytesOf(t *testing.T, v any) []byte {
	t.Helper()
	if s, ok := v.(string); ok {
		return []byte(s)
	}
	h, ok := jsGet(v, "$hex").(string)
	if !ok {
		t.Fatalf("golden value is neither a string nor a $hex buffer: %s", Stringify(v))
	}
	return mustHex(t, h)
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	if b == nil {
		b = []byte{}
	}
	return b
}

// jsBuf is how the generator writes a Buffer.
func jsBuf(b []byte) *JSONObject { return NewJSONObject("$hex", hex.EncodeToString(b)) }

// canon renders a dynamic JSON value with sorted keys and normalised numbers,
// so two values can be compared regardless of key order.
func canon(t *testing.T, v any) string {
	t.Helper()
	var generic any
	if err := json.Unmarshal([]byte(Stringify(v)), &generic); err != nil {
		t.Fatalf("canon: %v (%s)", err, Stringify(v))
	}
	out, err := json.Marshal(generic)
	if err != nil {
		t.Fatalf("canon: %v", err)
	}
	return string(out)
}

func assertSameJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	g, w := canon(t, got), canon(t, want)
	if g != w {
		t.Errorf("%s mismatch\n got: %s\nwant: %s", what, g, w)
	}
}

// gNum decodes a number the generator may have written as a string for
// non-finite values ("NaN", "Infinity", "-Infinity").
func gNum(v any) float64 {
	if s, ok := v.(string); ok {
		switch s {
		case "NaN":
			return math.NaN()
		case "Infinity":
			return math.Inf(1)
		case "-Infinity":
			return math.Inf(-1)
		}
	}
	return jsToNumber(v)
}
