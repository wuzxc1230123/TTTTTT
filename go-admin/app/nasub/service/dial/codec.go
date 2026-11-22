package dial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Codec is a named set of field specs plus the passthrough list: one row of
// an upstream payload ↔ a canonical Row.
type Codec struct {
	name  string
	specs map[string]FieldSpec
	order []string // canonical field names in declaration order
	keep  []string // upstream paths kept verbatim into Row.Extra
}

// NewCodec builds and validates a codec from its declared form. specs keys
// are canonical field names; keep holds upstream paths copied verbatim into
// Row.Extra.
func NewCodec(name string, specs map[string]FieldSpec, keep []string) (Codec, error) {
	c := Codec{name: name, specs: map[string]FieldSpec{}, order: make([]string, 0, len(specs)), keep: keep}
	for name, spec := range specs {
		if err := validateSpec(spec); err != nil {
			return Codec{}, fmt.Errorf("codec %s field %s: %w", name, name, err)
		}
		c.specs[name] = spec
		c.order = append(c.order, name)
	}
	for _, p := range keep {
		if _, _, err := pathParts(p); err != nil {
			return Codec{}, fmt.Errorf("codec %s keep path %q: %w", name, p, err)
		}
	}
	return c, nil
}

func validateSpec(spec FieldSpec) error {
	if spec.Const != nil {
		if spec.From != "" || spec.Type != "" || len(spec.Enum) > 0 || spec.Split != "" {
			return fmt.Errorf("const excludes from/type/enum/split")
		}
		return nil
	}
	if spec.From == "" {
		return fmt.Errorf("from is required")
	}
	if _, _, err := pathParts(spec.From); err != nil {
		return err
	}
	switch spec.Type {
	case "", "string", "int", "int64", "int-ptr", "int64-ptr", "float", "float-ptr", "bool", "bool-ptr", "unixsec", "unixms", "time":
	default:
		return fmt.Errorf("unknown type %q", spec.Type)
	}
	if spec.Split != "" && spec.Type != "" && spec.Type != "string" {
		return fmt.Errorf("split applies to string leaves only")
	}
	for k, v := range spec.Enum {
		if k == "" || v == "" {
			return fmt.Errorf("enum entries must be non-empty")
		}
	}
	return nil
}

// Decode maps one upstream row to a canonical Row.
func (c Codec) Decode(raw json.RawMessage) (Row, error) {
	var root any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&root); err != nil {
		return Row{}, fmt.Errorf("codec %s: bad row json: %w", c.name, err)
	}
	row := Row{Values: map[string]any{}}
	for _, name := range c.order {
		spec := c.specs[name]
		leaf, _ := pathGet(root, spec.From)
		v, missing, err := specValue(spec, leaf)
		if err != nil {
			return Row{}, fmt.Errorf("codec %s field %s: %w", c.name, name, err)
		}
		if missing {
			continue
		}
		row.Values[name] = v
	}
	if len(c.keep) > 0 {
		extra := map[string]any{}
		for _, p := range c.keep {
			if v, ok := pathGet(root, p); ok {
				pathSet(extra, p, v)
			}
		}
		if len(extra) > 0 {
			b, err := json.Marshal(extra)
			if err != nil {
				return Row{}, fmt.Errorf("codec %s: extra: %w", c.name, err)
			}
			row.Extra = b
		}
	}
	return row, nil
}

// Encode builds an upstream payload from canonical values: values' keys are
// codec field names; enums run in reverse, splits join. The payload lands at
// the codec fields' own paths — for flat codecs that is a flat object.
func (c Codec) Encode(values map[string]any) (json.RawMessage, error) {
	tree := map[string]any{}
	for _, name := range c.order {
		spec := c.specs[name]
		if spec.Const != nil {
			pathSet(tree, spec.From, spec.Const)
			continue
		}
		v, ok := values[name]
		if !ok || v == nil {
			continue
		}
		out, err := encodeValue(spec, v)
		if err != nil {
			return nil, fmt.Errorf("codec %s field %s: %w", c.name, name, err)
		}
		if out != nil {
			pathSet(tree, spec.From, out)
		}
	}
	b, err := json.Marshal(tree)
	if err != nil {
		return nil, fmt.Errorf("codec %s: marshal: %w", c.name, err)
	}
	return b, nil
}

// encodeValue is the reverse of specValue: canonical value → upstream leaf.
func encodeValue(spec FieldSpec, v any) (any, error) {
	// enums reverse: canonical string → the upstream's own representation
	if len(spec.Enum) > 0 {
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("want string for enum, got %T", v)
		}
		for rawKey, canonical := range spec.Enum {
			if canonical == s {
				return enumUpstream(rawKey), nil
			}
		}
		return nil, fmt.Errorf("enum has no entry for %q", s)
	}
	if spec.Split != "" {
		strs, ok := v.([]string)
		if !ok {
			return nil, fmt.Errorf("want []string to join, got %T", v)
		}
		return strings.Join(strs, spec.Split), nil
	}
	return coerceOut(v, spec.Type)
}

// enumUpstream restores the upstream's own JSON form for an enum key: JSON
// numbers stay numbers, everything else the string.
func enumUpstream(rawKey string) any {
	if n, err := strconv.ParseInt(rawKey, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(rawKey, 64); err == nil {
		return f
	}
	return rawKey
}

func coerceOut(v any, typ string) (any, error) {
	switch typ {
	case "unixsec", "unixms", "int", "int64":
		n, err := outInt(v)
		if err != nil {
			return nil, err
		}
		if typ == "unixms" {
			n *= 1000
		}
		return n, nil
	case "int-ptr", "int64-ptr":
		switch t := v.(type) {
		case nil:
			return nil, nil
		case int64:
			return t, nil
		case int:
			return int64(t), nil
		}
		return outInt(v)
	case "float", "float-ptr":
		switch t := v.(type) {
		case nil:
			return nil, nil
		case float64:
			return t, nil
		case int64:
			return float64(t), nil
		}
		return nil, fmt.Errorf("want float, got %T", v)
	case "bool", "bool-ptr":
		switch t := v.(type) {
		case nil:
			return nil, nil
		case bool:
			return t, nil
		}
		return nil, fmt.Errorf("want bool, got %T", v)
	default: // "", string
		switch t := v.(type) {
		case string:
			return t, nil
		case *string:
			if t == nil {
				return nil, nil
			}
			return *t, nil
		case int64:
			return strconv.FormatInt(t, 10), nil
		}
		return nil, fmt.Errorf("want string, got %T", v)
	}
}

func outInt(v any) (int64, error) {
	switch t := v.(type) {
	case int64:
		return t, nil
	case int:
		return int64(t), nil
	case string:
		return strconv.ParseInt(t, 10, 64)
	}
	return 0, fmt.Errorf("want integer, got %T", v)
}

// EnumUpstream is the reverse enum lookup a write-side needs: the canonical
// value's upstream form (JSON numbers stay numbers). ok=false when the field
// has no enum or does not know the value.
func (c Codec) EnumUpstream(field, canonical string) (any, bool) {
	spec, ok := c.specs[field]
	if !ok || len(spec.Enum) == 0 {
		return nil, false
	}
	for rawKey, value := range spec.Enum {
		if value == canonical {
			return enumUpstream(rawKey), true
		}
	}
	return nil, false
}

// HasField reports the codec maps a canonical field.
func (c Codec) HasField(name string) bool {
	_, ok := c.specs[name]
	return ok
}

// pathGet walks a "$.a.b[0]" path through a decoded JSON tree. "$" or "" is
// the root itself.
func pathGet(root any, path string) (any, bool) {
	parts, _, err := pathParts(path)
	if err != nil {
		return nil, false
	}
	cur := root
	for _, p := range parts {
		switch {
		case p.isIndex:
			arr, ok := cur.([]any)
			if !ok || p.index >= len(arr) {
				return nil, false
			}
			cur = arr[p.index]
		default:
			obj, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			cur, ok = obj[p.name]
			if !ok {
				return nil, false
			}
		}
	}
	return cur, true
}

// pathSet plants a value at a "$.a.b" path, building intermediate objects.
func pathSet(tree map[string]any, path string, value any) error {
	parts, _, err := pathParts(path)
	if err != nil {
		return err
	}
	cur := tree
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p.name] = value
			return nil
		}
		next, ok := cur[p.name].(map[string]any)
		if !ok {
			next = map[string]any{}
			cur[p.name] = next
		}
		cur = next
	}
	return nil
}

type pathPart struct {
	name    string
	isIndex bool
	index   int
}

// pathParts parses the small path grammar the codecs support: "$.a.b" and
// "$.a[0]" (one nesting level of array indexes). Root-only "$" yields no
// parts.
func pathParts(path string) ([]pathPart, string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, "", fmt.Errorf("empty path")
	}
	rest := p
	if rest == "$" {
		return nil, p, nil
	}
	if strings.HasPrefix(rest, "$.") {
		rest = rest[2:]
	} else if strings.HasPrefix(rest, "$") {
		rest = rest[1:]
	}
	if rest == "" {
		return nil, p, nil
	}
	var out []pathPart
	for seg := range strings.SplitSeq(rest, ".") {
		if seg == "" {
			return nil, "", fmt.Errorf("empty segment in path %q", path)
		}
		if strings.HasSuffix(seg, "]") {
			open := strings.Index(seg, "[")
			if open < 0 {
				return nil, "", fmt.Errorf("bad index segment %q in path %q", seg, path)
			}
			idx, err := strconv.Atoi(seg[open+1 : len(seg)-1])
			if err != nil || idx < 0 {
				return nil, "", fmt.Errorf("bad index %q in path %q", seg[open+1:len(seg)-1], path)
			}
			if open > 0 {
				out = append(out, pathPart{name: seg[:open]})
			}
			out = append(out, pathPart{isIndex: true, index: idx})
			continue
		}
		out = append(out, pathPart{name: seg})
	}
	return out, p, nil
}
