package canonical

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// OMap is a JSON object that keeps its members in insertion order, so the generated schemas come out
// member for member as zod writes them (and so code generators see the same declaration order).
type OMap struct {
	keys []string
	vals map[string]any
}

// Set adds or replaces a member, keeping the position of an existing one.
func (o *OMap) Set(k string, v any) *OMap {
	if o.vals == nil {
		o.vals = map[string]any{}
	}
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
	return o
}

// Get returns a member.
func (o *OMap) Get(k string) (any, bool) { v, ok := o.vals[k]; return v, ok }

// Keys returns the members in order.
func (o *OMap) Keys() []string { return o.keys }

// MarshalJSON writes the members in order.
func (o *OMap) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		vb, err := json.Marshal(o.vals[k])
		if err != nil {
			return nil, err
		}
		b.Write(vb)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// DecodeOrdered decodes JSON text keeping member order: objects become *OMap, numbers float64.
func DecodeOrdered(text []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	return decodeOrdered(dec)
}

func decodeOrdered(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '[' {
			list := []any{}
			for dec.More() {
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
		o := &OMap{}
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeOrdered(dec)
			if err != nil {
				return nil, err
			}
			o.Set(k.(string), v)
		}
		_, err := dec.Token()
		return o, err
	case json.Number:
		return strconv.ParseFloat(string(t), 64)
	}
	return tok, nil
}
