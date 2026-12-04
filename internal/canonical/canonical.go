// Package canonical is a byte-exact port of project-cv's `canonical()` (src/model.ts) and of the
// fingerprint built on it (src/merge.ts), kept as halcyon's permanent algorithm (design D11).
//
// The rules are those of JavaScript's JSON.stringify applied to a value with its object keys sorted:
//
//   - object keys sorted by UTF-16 code unit (JS `<` on strings), members whose value is undefined
//     dropped (Go: a map entry holding Undefined);
//   - strings escaped only for `"`, `\` and control characters below 0x20, using the short forms
//     \b \f \n \r \t and \u00xx (lower-case hex) for the rest; no escaping of < > & or non-ASCII;
//   - numbers formatted as Number.prototype.toString: shortest round-trip digits, no exponent for
//     1e-7 <= |x| < 1e21, otherwise d[.ddd]e±n;
//   - a top-level or array-element undefined becomes "null".
//
// Every value stored in a `*_json` column of the store goes through Marshal, so the dump is stable.
package canonical

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// undefinedT marks JavaScript's undefined: dropped as an object member, "null" elsewhere.
type undefinedT struct{}

// Undefined is the Go stand-in for JavaScript's undefined.
var Undefined any = undefinedT{}

// String returns canonical(v) for a value made of nil, bool, float64/ints, json.Number, string,
// []any and map[string]any (the shapes encoding/json decodes into). Any other Go value is first
// round-tripped through encoding/json.
func String(v any) string {
	var b strings.Builder
	write(&b, normalize(v))
	return b.String()
}

// Marshal is String as bytes.
func Marshal(v any) []byte { return []byte(String(v)) }

// Normalize re-encodes JSON text in canonical form.
func Normalize(text []byte) (string, error) {
	v, err := Decode(text)
	if err != nil {
		return "", err
	}
	return String(v), nil
}

// Decode parses JSON text into the generic shapes String understands (numbers as float64, as JS does).
func Decode(text []byte) (any, error) {
	var v any
	d := json.NewDecoder(bytes.NewReader(text))
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if d.More() {
		return nil, fmt.Errorf("canonical: trailing data after JSON value")
	}
	return v, nil
}

func normalize(v any) any {
	switch x := v.(type) {
	case nil, bool, string, float64, undefinedT, []any, map[string]any:
		return v
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return x.String()
		}
		return f
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case uint:
		return float64(x)
	case uint64:
		return float64(x)
	case float32:
		return float64(x)
	case []string:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = s
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(x))
		for k, s := range x {
			out[k] = s
		}
		return out
	}
	// Typed structs, slices and maps: let encoding/json decide what they look like.
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("canonical: cannot encode %T: %v", v, err))
	}
	out, err := Decode(raw)
	if err != nil {
		panic(fmt.Sprintf("canonical: cannot decode %T: %v", v, err))
	}
	return out
}

func write(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil, undefinedT:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case float64:
		b.WriteString(Number(x))
	case string:
		Quote(b, x)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			write(b, normalize(e))
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k, e := range x {
			if _, undef := e.(undefinedT); undef {
				continue
			}
			keys = append(keys, k)
		}
		SortKeys(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			Quote(b, k)
			b.WriteByte(':')
			write(b, normalize(x[k]))
		}
		b.WriteByte('}')
	default:
		write(b, normalize(v))
	}
}

// SortKeys sorts strings the way JavaScript's `<` compares them: by UTF-16 code unit.
func SortKeys(keys []string) {
	sort.Slice(keys, func(i, j int) bool { return LessUTF16(keys[i], keys[j]) })
}

// LessUTF16 reports a < b under JavaScript string comparison.
func LessUTF16(a, b string) bool {
	if isASCII(a) && isASCII(b) {
		return a < b
	}
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Quote writes s as JSON.stringify would.
func Quote(b *strings.Builder, s string) {
	const hexdigits = "0123456789abcdef"
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hexdigits[r>>4])
				b.WriteByte(hexdigits[r&0xf])
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// Number formats f as JavaScript's Number.prototype.toString (and JSON.stringify) does.
func Number(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "null" // JSON.stringify(NaN) === "null"
	}
	if f == 0 {
		return "0" // also for -0
	}
	neg := f < 0
	if neg {
		f = -f
	}
	// Shortest digits that round-trip, as both V8 and strconv compute them.
	e := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde±xx
	mant, expStr, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, _ := strconv.Atoi(expStr)
	k := len(digits)
	n := exp + 1 // position of the decimal point relative to the digits

	var out string
	switch {
	case k <= n && n <= 21:
		out = digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		out = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		out = "0." + strings.Repeat("0", -n) + digits
	default:
		sign := "+"
		if n-1 < 0 {
			sign = "-"
		}
		ee := n - 1
		if ee < 0 {
			ee = -ee
		}
		if k == 1 {
			out = digits + "e" + sign + strconv.Itoa(ee)
		} else {
			out = digits[:1] + "." + digits[1:] + "e" + sign + strconv.Itoa(ee)
		}
	}
	if neg {
		return "-" + out
	}
	return out
}

// Candidate is one source's value for a decision path.
type Candidate struct {
	SourceID string
	Value    any
}

// Fingerprint is project-cv's `fingerprint()` (src/merge.ts): candidates sorted by source id, each
// written as `id=canonical(value)`, joined with "|", hashed with SHA-256, first 12 hex characters.
func Fingerprint(cands []Candidate) string {
	sorted := make([]Candidate, len(cands))
	copy(sorted, cands)
	sort.SliceStable(sorted, func(i, j int) bool { return LessUTF16(sorted[i].SourceID, sorted[j].SourceID) })
	parts := make([]string, len(sorted))
	for i, c := range sorted {
		parts[i] = c.SourceID + "=" + String(c.Value)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])[:12]
}

// TranslationPrefix marks the fingerprint of a translation, which is taken over its original.
const TranslationPrefix = "translated-from:"

// TranslationFingerprint fingerprints a translation against the original text it was made from.
func TranslationFingerprint(originalLang string, original any) string {
	return TranslationPrefix + Fingerprint([]Candidate{{SourceID: originalLang, Value: original}})
}

// Equal reports whether two values are the same under canonical() (project-cv's `sameValue`).
func Equal(a, b any) bool { return String(a) == String(b) }

// SHA256Hex is the hex SHA-256 of b.
func SHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
