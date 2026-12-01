package callengine

// Dynamic JSON values with JavaScript semantics.
//
// The JS call engine passes loosely typed objects around (call events, IPC
// messages, signalling params, extendData). This file is the Go counterpart
// of those "Record<string, unknown>" values:
//
//	JS value                     Go value
//	object                       *JSONObject (keeps JS property order)
//	array                        []any
//	string                       string
//	number                       json.Number (parsed) or any Go int/uint/float
//	boolean                      bool
//	null                         nil
//	undefined (absent property)  jsUndefined (only returned by jsGet/jsIndex)
//
// Exported: JSONObject, NewJSONObject, ParseJSON, ParseJSONObject, Stringify, Ptr.
// Unexported helpers (usable by the rest of the package, including the
// ZaloRtcSession port): jsGet, jsIndex, jsNullish, jsCoalesce, jsTruthy,
// jsIsString, jsIsNumber, jsToString, jsToNumber, jsToUint32, jsToInt64,
// jsToInt, jsParseInt10, jsObject.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Ptr returns a pointer to v. Optional fields with a non-zero default are
// pointers throughout this package (nil = "undefined" in the JS options).
func Ptr[T any](v T) *T { return &v }

// jsUndefinedT is the type of the JS `undefined` value.
type jsUndefinedT struct{}

// jsUndefined is what a missing property reads as.
var jsUndefined = jsUndefinedT{}

// JSONObject is a JSON object that keeps keys in JavaScript property order:
// canonical array-index keys ("0", "17", ...) first in ascending numeric
// order, then every other key in insertion order. JSON.stringify of the JS
// object and Stringify of the JSONObject therefore produce the same text.
//
// A nil *JSONObject reads as an empty object. It is not safe for concurrent
// mutation.
type JSONObject struct {
	keys []string
	vals map[string]any
}

// NewJSONObject builds an object from alternating key, value arguments.
func NewJSONObject(kv ...any) *JSONObject {
	o := &JSONObject{vals: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		o.Set(fmt.Sprint(kv[i]), kv[i+1])
	}
	return o
}

// arrayIndexKey reports whether k is a canonical JS array index (0..2^32-2).
func arrayIndexKey(k string) (uint32, bool) {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	if err != nil || n > 0xfffffffe {
		return 0, false
	}
	return uint32(n), true
}

// Len returns the number of keys.
func (o *JSONObject) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// Keys returns the keys in JS property order.
func (o *JSONObject) Keys() []string {
	if o == nil {
		return nil
	}
	return append([]string(nil), o.keys...)
}

// Has reports whether the key is present (even with a null value).
func (o *JSONObject) Has(k string) bool {
	if o == nil {
		return false
	}
	_, ok := o.vals[k]
	return ok
}

// Get returns the value of k; ok is false when the key is absent.
func (o *JSONObject) Get(k string) (v any, ok bool) {
	if o == nil {
		return nil, false
	}
	v, ok = o.vals[k]
	return v, ok
}

// GetString returns the value of k when it is a JSON string, "" otherwise.
func (o *JSONObject) GetString(k string) string {
	v, _ := o.Get(k)
	s, _ := v.(string)
	return s
}

// GetObject returns the value of k when it is a JSON object, nil otherwise.
func (o *JSONObject) GetObject(k string) *JSONObject {
	v, _ := o.Get(k)
	obj, _ := v.(*JSONObject)
	return obj
}

// Set stores v under k and returns o. An existing key keeps its position
// (like assigning to a JS property).
func (o *JSONObject) Set(k string, v any) *JSONObject {
	if o.vals == nil {
		o.vals = map[string]any{}
	}
	if _, exists := o.vals[k]; !exists {
		if idx, isIdx := arrayIndexKey(k); isIdx {
			// Insert among the leading index keys, ascending.
			pos := sort.Search(len(o.keys), func(i int) bool {
				other, otherIsIdx := arrayIndexKey(o.keys[i])
				return !otherIsIdx || other > idx
			})
			o.keys = append(o.keys, "")
			copy(o.keys[pos+1:], o.keys[pos:])
			o.keys[pos] = k
		} else {
			o.keys = append(o.keys, k)
		}
	}
	o.vals[k] = v
	return o
}

// Delete removes k.
func (o *JSONObject) Delete(k string) {
	if o == nil {
		return
	}
	if _, ok := o.vals[k]; !ok {
		return
	}
	delete(o.vals, k)
	for i, key := range o.keys {
		if key == k {
			o.keys = append(o.keys[:i], o.keys[i+1:]...)
			break
		}
	}
}

// Clone returns a shallow copy (JS `{...o}`).
func (o *JSONObject) Clone() *JSONObject {
	c := NewJSONObject()
	c.Merge(o)
	return c
}

// Merge copies every key of other into o (JS `Object.assign(o, other)`) and
// returns o.
func (o *JSONObject) Merge(other *JSONObject) *JSONObject {
	if other == nil {
		return o
	}
	for _, k := range other.keys {
		o.Set(k, other.vals[k])
	}
	return o
}

// MarshalJSON writes the object like JSON.stringify.
func (o *JSONObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	writeJSON(&buf, o)
	return buf.Bytes(), nil
}

// UnmarshalJSON parses a JSON object keeping key order.
func (o *JSONObject) UnmarshalJSON(data []byte) error {
	v, err := ParseJSON(data)
	if err != nil {
		return err
	}
	obj, ok := v.(*JSONObject)
	if !ok || obj == nil {
		return errors.New("zalo call: JSON value is not an object")
	}
	*o = *obj
	return nil
}

// String returns JSON.stringify(o).
func (o *JSONObject) String() string { return Stringify(o) }

// ParseJSON is JSON.parse: objects become *JSONObject, arrays []any, numbers
// json.Number, and null nil.
func ParseJSON(data []byte) (any, error) {
	if !json.Valid(data) {
		return nil, errors.New("zalo call: invalid JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeJSONValue(dec)
	if err != nil {
		return nil, fmt.Errorf("zalo call: invalid JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("zalo call: invalid JSON: trailing data")
	}
	return v, nil
}

// ParseJSONObject parses data and requires the result to be a JSON object.
func ParseJSONObject(data []byte) (*JSONObject, error) {
	v, err := ParseJSON(data)
	if err != nil {
		return nil, err
	}
	obj, ok := v.(*JSONObject)
	if !ok || obj == nil {
		return nil, errors.New("zalo call: JSON value is not an object")
	}
	return obj, nil
}

func decodeJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := tok.(json.Delim)
	if !isDelim {
		return tok, nil
	}
	switch delim {
	case '{':
		o := NewJSONObject()
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k, ok := kt.(string)
			if !ok {
				return nil, errors.New("object key is not a string")
			}
			v, err := decodeJSONValue(dec)
			if err != nil {
				return nil, err
			}
			o.Set(k, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return o, nil
	case '[':
		arr := []any{}
		for dec.More() {
			v, err := decodeJSONValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return arr, nil
	}
	return nil, fmt.Errorf("unexpected delimiter %q", delim)
}

// Stringify is JSON.stringify(v): compact, no HTML escaping, object keys in
// JS property order, undefined properties dropped. Values that are not one of
// the dynamic kinds above (structs, maps, ...) go through encoding/json.
func Stringify(v any) string {
	var buf bytes.Buffer
	writeJSON(&buf, v)
	return buf.String()
}

func writeJSON(buf *bytes.Buffer, v any) {
	switch t := v.(type) {
	case nil, jsUndefinedT:
		buf.WriteString("null")
	case *JSONObject:
		if t == nil {
			buf.WriteString("null")
			return
		}
		buf.WriteByte('{')
		first := true
		for _, k := range t.keys {
			val := t.vals[k]
			if _, undef := val.(jsUndefinedT); undef {
				continue
			}
			if !first {
				buf.WriteByte(',')
			}
			first = false
			writeJSString(buf, k)
			buf.WriteByte(':')
			writeJSON(buf, val)
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, el := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSON(buf, el)
		}
		buf.WriteByte(']')
	case string:
		writeJSString(buf, t)
	case json.Number:
		writeJSNumber(buf, t)
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			buf.WriteString("null")
			return
		}
		buf.WriteString(jsNumberString(t))
	case float32:
		writeJSON(buf, float64(t))
	default:
		writeJSONEncoded(buf, v)
	}
}

// writeJSNumber writes a parsed JSON number the way JSON.stringify prints the
// JS number it became (2.50 -> 2.5, 1E3 -> 1000, -0 -> 0).
//
// Deliberate difference from JS: an integer literal keeps all its digits,
// even beyond 2^53 (JS would print 12345678901234567890 as
// 12345678901234567000).
func writeJSNumber(buf *bytes.Buffer, n json.Number) {
	s := string(n)
	switch {
	case s == "":
		buf.WriteByte('0')
	case jsIntLiteralRe.MatchString(s):
		if strings.Trim(s, "-0") == "" {
			buf.WriteByte('0')
			return
		}
		buf.WriteString(s)
	default:
		f := jsToNumber(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			buf.WriteString("null")
			return
		}
		buf.WriteString(jsNumberString(f))
	}
}

const jsHexDigits = "0123456789abcdef"

// writeJSString quotes s exactly like JSON.stringify: only `"`, `\` and
// control characters are escaped (so `<`, `>`, `&`, U+2028 and U+2029 stay
// literal, unlike encoding/json).
func writeJSString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != '"' && c != '\\' {
			continue
		}
		buf.WriteString(s[start:i])
		start = i + 1
		switch c {
		case '"':
			buf.WriteString(`\"`)
		case '\\':
			buf.WriteString(`\\`)
		case '\b':
			buf.WriteString(`\b`)
		case '\f':
			buf.WriteString(`\f`)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			buf.WriteString(`\u00`)
			buf.WriteByte(jsHexDigits[c>>4])
			buf.WriteByte(jsHexDigits[c&0x0f])
		}
	}
	buf.WriteString(s[start:])
	buf.WriteByte('"')
}

// writeJSONEncoded falls back to encoding/json (without HTML escaping) for
// values that are not dynamic JSON kinds (structs, maps, Go integers, ...).
func writeJSONEncoded(buf *bytes.Buffer, v any) {
	var tmp bytes.Buffer
	enc := json.NewEncoder(&tmp)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		buf.WriteString("null")
		return
	}
	buf.Write(bytes.TrimRight(tmp.Bytes(), "\n"))
}

// jsObject converts v to *JSONObject when it is a JSON object (also accepts a
// Go map[string]any, with keys sorted), nil otherwise.
func jsObject(v any) *JSONObject {
	switch t := v.(type) {
	case *JSONObject:
		return t
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		o := NewJSONObject()
		for _, k := range keys {
			o.Set(k, t[k])
		}
		return o
	}
	return nil
}

// jsGet is the property access `v[key]`: jsUndefined unless v is an object
// that has the key.
func jsGet(v any, key string) any {
	if o, ok := v.(*JSONObject); ok && o != nil {
		if val, has := o.vals[key]; has {
			return val
		}
	}
	return jsUndefined
}

// jsIndex is `v[i]` on an array.
func jsIndex(v any, i int) any {
	if arr, ok := v.([]any); ok && i >= 0 && i < len(arr) {
		return arr[i]
	}
	return jsUndefined
}

// jsNullish reports `v == null` (null or undefined).
func jsNullish(v any) bool {
	if v == nil {
		return true
	}
	switch t := v.(type) {
	case jsUndefinedT:
		return true
	case *JSONObject:
		return t == nil
	}
	return false
}

// jsIsUndefined reports `v === undefined`.
func jsIsUndefined(v any) bool {
	_, ok := v.(jsUndefinedT)
	return ok
}

// jsCoalesce is `a ?? b ?? c ...`: the first non-nullish value, else the last.
func jsCoalesce(vs ...any) any {
	for _, v := range vs {
		if !jsNullish(v) {
			return v
		}
	}
	if len(vs) == 0 {
		return jsUndefined
	}
	return vs[len(vs)-1]
}

// jsIsString reports `typeof v === "string"`.
func jsIsString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// jsIsNumber reports `typeof v === "number"`.
func jsIsNumber(v any) bool {
	switch v.(type) {
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	}
	return false
}

// jsIsArray reports Array.isArray(v).
func jsIsArray(v any) ([]any, bool) {
	arr, ok := v.([]any)
	return arr, ok
}

// jsTruthy is Boolean(v).
func jsTruthy(v any) bool {
	if jsNullish(v) {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t != ""
	}
	if jsIsNumber(v) {
		f := jsToNumber(v)
		return f != 0 && !math.IsNaN(f)
	}
	return true
}

var jsDecimalRe = regexp.MustCompile(`^[+-]?(\d+\.?\d*([eE][+-]?\d+)?|\.\d+([eE][+-]?\d+)?)$`)

func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == '\uFEFF' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' ||
			r == '\u00A0' || r == '\u1680' || (r >= '\u2000' && r <= '\u200A') ||
			r == '\u2028' || r == '\u2029' || r == '\u202F' || r == '\u205F' || r == '\u3000'
	})
}

// jsToNumber is Number(v).
func jsToNumber(v any) float64 {
	switch t := v.(type) {
	case nil:
		return 0
	case jsUndefinedT:
		return math.NaN()
	case bool:
		if t {
			return 1
		}
		return 0
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return math.NaN()
		}
		return f
	case float64:
		return t
	case float32:
		return float64(t)
	case int:
		return float64(t)
	case int8:
		return float64(t)
	case int16:
		return float64(t)
	case int32:
		return float64(t)
	case int64:
		return float64(t)
	case uint:
		return float64(t)
	case uint8:
		return float64(t)
	case uint16:
		return float64(t)
	case uint32:
		return float64(t)
	case uint64:
		return float64(t)
	case string:
		s := jsTrim(t)
		if s == "" {
			return 0
		}
		switch s {
		case "Infinity", "+Infinity":
			return math.Inf(1)
		case "-Infinity":
			return math.Inf(-1)
		}
		if len(s) > 2 && s[0] == '0' {
			base := 0
			switch s[1] {
			case 'x', 'X':
				base = 16
			case 'o', 'O':
				base = 8
			case 'b', 'B':
				base = 2
			}
			if base != 0 {
				n, ok := new(big.Int).SetString(s[2:], base)
				if !ok || strings.ContainsAny(s[2:], "+-_") {
					return math.NaN()
				}
				f, _ := new(big.Float).SetInt(n).Float64()
				return f
			}
		}
		if !jsDecimalRe.MatchString(s) {
			return math.NaN()
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return math.NaN()
		}
		return f
	case []any:
		// Number([]) = 0, Number([x]) = Number(String(x)).
		return jsToNumber(jsToString(t))
	}
	if o, ok := v.(*JSONObject); ok && o == nil {
		return 0
	}
	return math.NaN()
}

// jsNumberString is String(f) for a JS number.
func jsNumberString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	abs := math.Abs(f)
	if abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	s := strconv.FormatFloat(f, 'e', -1, 64)
	// Go: 1e-07 / 1e+21, JS: 1e-7 / 1e+21.
	if i := strings.IndexByte(s, 'e'); i >= 0 {
		mant, exp := s[:i], s[i+1:]
		sign := exp[:1]
		digits := strings.TrimLeft(exp[1:], "0")
		if digits == "" {
			digits = "0"
		}
		s = mant + "e" + sign + digits
	}
	return s
}

var jsIntLiteralRe = regexp.MustCompile(`^-?\d+$`)

// jsToString is String(v).
//
// Deliberate difference from JS: an integer JSON literal keeps all its digits
// (JS would round a 19-digit Zalo ID given as a JSON number to 2^53
// precision).
func jsToString(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case jsUndefinedT:
		return "undefined"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	case json.Number:
		s := string(t)
		if jsIntLiteralRe.MatchString(s) {
			if s == "-0" {
				return "0"
			}
			return s
		}
		return jsNumberString(jsToNumber(t))
	case int:
		return strconv.FormatInt(int64(t), 10)
	case int8:
		return strconv.FormatInt(int64(t), 10)
	case int16:
		return strconv.FormatInt(int64(t), 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint:
		return strconv.FormatUint(uint64(t), 10)
	case uint8:
		return strconv.FormatUint(uint64(t), 10)
	case uint16:
		return strconv.FormatUint(uint64(t), 10)
	case uint32:
		return strconv.FormatUint(uint64(t), 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float64:
		return jsNumberString(t)
	case float32:
		return jsNumberString(float64(t))
	case []any:
		parts := make([]string, len(t))
		for i, el := range t {
			if !jsNullish(el) {
				parts[i] = jsToString(el)
			}
		}
		return strings.Join(parts, ",")
	case *JSONObject:
		if t == nil {
			return "null"
		}
		return "[object Object]"
	}
	return fmt.Sprint(v)
}

// jsToUint32 is `f >>> 0` (ToUint32).
func jsToUint32(f float64) uint32 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	t := math.Trunc(f)
	m := math.Mod(t, 4294967296)
	if m < 0 {
		m += 4294967296
	}
	return uint32(m)
}

// jsToInt64 truncates a JS number to int64 (NaN and infinities become 0).
func jsToInt64(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f >= math.MaxInt64 {
		return math.MaxInt64
	}
	if f <= math.MinInt64 {
		return math.MinInt64
	}
	return int64(f)
}

// jsToInt truncates a JS number to int (NaN and infinities become 0).
func jsToInt(f float64) int { return int(jsToInt64(f)) }

// jsParseInt10 is Number.parseInt(s, 10): NaN when s has no leading integer.
func jsParseInt10(s string) float64 {
	s = strings.TrimLeftFunc(s, func(r rune) bool { return jsTrim(string(r)) == "" })
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:end], 64)
	if neg {
		f = -f
	}
	return f
}
