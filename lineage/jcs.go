package lineage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// SigningPayload is the exact UTF-8 text a signature over r covers: the
// RFC 8785 (JCS) canonical JSON of an object holding the fields of the
// normalised record named in signature.signedFields (DefaultSignedFields when
// signedFields is absent), each only if present. Any field may be named,
// including keys this version does not know. Verifying a signature over it is
// the application's job.
func SigningPayload(r *Record) ([]byte, error) {
	raw, err := json.Marshal(r.Normalized())
	if err != nil {
		return nil, err
	}
	var all map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&all); err != nil {
		return nil, err
	}
	fields := DefaultSignedFields
	if r.Signature != nil && r.Signature.SignedFields != nil {
		fields = r.Signature.SignedFields
	}
	signed := map[string]any{}
	for _, f := range fields {
		if v, ok := all[f]; ok {
			signed[f] = v
		}
	}
	return Canonicalize(signed)
}

// Canonicalize writes v as RFC 8785 (JCS) canonical JSON. v is what
// encoding/json decodes into an any (objects as map[string]any, arrays as
// []any, json.Number or float64, string, bool, nil); a json.RawMessage is
// decoded first.
func Canonicalize(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := jcsValue(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// CanonicalizeJSON is Canonicalize over JSON text.
func CanonicalizeJSON(data []byte) ([]byte, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("lineage: trailing data after the JSON value")
	}
	return Canonicalize(v)
}

func jcsValue(b *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if x {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		jcsString(b, x)
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil {
			return fmt.Errorf("lineage: number %s: %w", x, err)
		}
		return jcsNumber(b, f)
	case float64:
		return jcsNumber(b, x)
	case int:
		return jcsNumber(b, float64(x))
	case int64:
		return jcsNumber(b, float64(x))
	case json.RawMessage:
		c, err := CanonicalizeJSON(x)
		if err != nil {
			return err
		}
		b.Write(c)
	case []any:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			if err := jcsValue(b, e); err != nil {
				return err
			}
		}
		b.WriteByte(']')
	case []string:
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			jcsString(b, e)
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return lessUTF16(keys[i], keys[j]) })
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			jcsString(b, k)
			b.WriteByte(':')
			if err := jcsValue(b, x[k]); err != nil {
				return err
			}
		}
		b.WriteByte('}')
	default:
		return fmt.Errorf("lineage: cannot canonicalize a %T", v)
	}
	return nil
}

// lessUTF16 orders property names by their UTF-16 code units, as JCS does.
// It differs from byte (code point) order only for characters above U+FFFF
// against U+E000..U+FFFF.
func lessUTF16(a, b string) bool {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}

// jcsString escapes as ECMAScript's JSON.stringify does: the two-character
// escapes for \b \t \n \f \r " \, \u00xx (lower-case hex) for the other
// control characters, and every other character as itself (no HTML
// escaping, U+2028 and U+2029 literal).
func jcsString(b *bytes.Buffer, s string) {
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
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

// jcsNumber writes f as ECMAScript's Number.prototype.toString does, which is
// what JCS requires.
func jcsNumber(b *bytes.Buffer, f float64) error {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return fmt.Errorf("lineage: %v has no JSON form", f)
	}
	if f == 0 {
		b.WriteByte('0') // -0 too
		return nil
	}
	if f < 0 {
		b.WriteByte('-')
		f = -f
	}
	// shortest round-trip digits and exponent: d.ddddde±x
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mant, expPart, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, err := strconv.Atoi(expPart)
	if err != nil {
		return err
	}
	k := len(digits)
	n := exp + 1 // the decimal point sits after n digits
	switch {
	case k <= n && n <= 21:
		b.WriteString(digits)
		b.WriteString(strings.Repeat("0", n-k))
	case 0 < n && n <= 21:
		b.WriteString(digits[:n])
		b.WriteByte('.')
		b.WriteString(digits[n:])
	case -6 < n && n <= 0:
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", -n))
		b.WriteString(digits)
	default:
		b.WriteString(digits[:1])
		if k > 1 {
			b.WriteByte('.')
			b.WriteString(digits[1:])
		}
		b.WriteByte('e')
		if n-1 >= 0 {
			b.WriteByte('+')
		}
		b.WriteString(strconv.Itoa(n - 1))
	}
	return nil
}
