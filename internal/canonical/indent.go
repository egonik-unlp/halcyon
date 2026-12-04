package canonical

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Indent re-formats JSON text the way JSON.stringify(value, null, 2) writes it: two-space indent,
// members in their given order, JavaScript string escaping and number formatting, `[]` and `{}`
// for empty containers. It is how halcyon writes exports that people diff and commit.
func Indent(text []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	var b strings.Builder
	if err := indentValue(dec, &b, 0); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("canonical: trailing data after JSON value")
	}
	return []byte(b.String()), nil
}

// MarshalIndent marshals a Go value (structs keep their field order) and indents it as Indent does.
func MarshalIndent(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return Indent(raw)
}

func indentValue(dec *json.Decoder, b *strings.Builder, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	return indentToken(dec, b, tok, depth)
}

func indentToken(dec *json.Decoder, b *strings.Builder, tok json.Token, depth int) error {
	pad := func(d int) { b.WriteString("\n" + strings.Repeat("  ", d)) }
	switch t := tok.(type) {
	case json.Delim:
		closing := json.Delim('}')
		if t == '[' {
			closing = ']'
		}
		b.WriteByte(byte(t))
		first := true
		for {
			next, err := dec.Token()
			if err != nil {
				return err
			}
			if next == closing {
				if !first {
					pad(depth)
				}
				b.WriteByte(byte(closing))
				return nil
			}
			if !first {
				b.WriteByte(',')
			}
			first = false
			pad(depth + 1)
			if t == '{' {
				Quote(b, next.(string))
				b.WriteString(": ")
				val, err := dec.Token()
				if err != nil {
					return err
				}
				if err := indentToken(dec, b, val, depth+1); err != nil {
					return err
				}
			} else if err := indentToken(dec, b, next, depth+1); err != nil {
				return err
			}
		}
	case string:
		Quote(b, t)
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil {
			return err
		}
		b.WriteString(Number(f))
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case nil:
		b.WriteString("null")
	}
	return nil
}
