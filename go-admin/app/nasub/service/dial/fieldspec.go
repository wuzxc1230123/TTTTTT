package dial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// FieldSpec declares how one canonical field is read from (or written to) an
// upstream payload. A string is shorthand for {"from": "<path>"}. The engine
// keeps the DSL deliberately small (design doc §5.1): paths, types, enums,
// split/join, defaults, constants, empty-as-null, and verbatim passthrough —
// anything more expressive belongs in a module's Go implementation.
type FieldSpec struct {
	From        string            `json:"from,omitempty"`
	Type        string            `json:"type,omitempty"` // "" (infer), string, int, int64, float, bool, unixsec, unixms, time(RFC3339)
	Enum        map[string]string `json:"enum,omitempty"`
	Default     any               `json:"default,omitempty"`
	Split       string            `json:"split,omitempty"`
	Trim        bool              `json:"trim,omitempty"`
	Const       any               `json:"const,omitempty"`
	EmptyAsNull bool              `json:"emptyAsNull,omitempty"`
	Scale       float64           `json:"scale,omitempty"` // decode 乘、encode 除（float 换算整数单位，如美元→微美元）
}

// UnmarshalJSON accepts the string shorthand and keeps unknown keys errors
// (the fail-fast rule runs here too).
func (f *FieldSpec) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var path string
		if err := json.Unmarshal(trimmed, &path); err != nil {
			return err
		}
		*f = FieldSpec{From: path}
		return nil
	}
	type plain FieldSpec
	var aux plain
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	dec.UseNumber() // consts and defaults keep json.Number, same as ParseDescriptor
	if err := dec.Decode(&aux); err != nil {
		return err
	}
	*f = FieldSpec(aux)
	return nil
}

// rawToKey renders an upstream value as the enum table's key: JSON numbers
// become plain integers ("1"), everything else its string form.
func rawToKey(v any) (string, bool) {
	switch t := v.(type) {
	case nil:
		return "", false
	case json.Number:
		return t.String(), true
	case string:
		return t, true
	case bool:
		return strconv.FormatBool(t), true
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return "", false
		}
		return string(b), true
	}
}

// coerce turns an upstream leaf into the canonical value the spec's type asks
// for. json.Number is the expected numeric carrier (decoding uses UseNumber).
func coerce(v any, typ string) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch typ {
	case "string":
		switch t := v.(type) {
		case string:
			return t, nil
		case json.Number:
			return t.String(), nil
		case bool:
			return strconv.FormatBool(t), nil
		}
		return nil, fmt.Errorf("codec: want string, got %T", v)
	case "": // infer: integral numbers int64, otherwise float64
		switch t := v.(type) {
		case string:
			return t, nil
		case bool:
			return t, nil
		}
		// json.Number 是常规载体；Go 原生数字来自构造式调用（const/default
		// 直接构造的 FieldSpec），一并归一接受。
		n, err := jsonNumber(v)
		if err != nil {
			return nil, fmt.Errorf("codec: cannot infer %T", v)
		}
		if i, err := n.Int64(); err == nil {
			return i, nil
		}
		f, err := n.Float64()
		if err != nil {
			return nil, fmt.Errorf("codec: infer number: %w", err)
		}
		return f, nil
	case "int", "int64":
		n, err := jsonNumber(v)
		if err != nil {
			return nil, err
		}
		i, err := n.Int64()
		if err != nil {
			return nil, fmt.Errorf("codec: %s is not an integer: %w", typ, err)
		}
		return i, nil
	case "time": // RFC3339 字符串或 unix 秒数字，统一成 unix 秒
		switch t := v.(type) {
		case string:
			if ts, err := time.Parse(time.RFC3339, t); err == nil {
				return ts.Unix(), nil
			}
			if n, err := strconv.ParseInt(t, 10, 64); err == nil {
				return n, nil
			}
			return nil, fmt.Errorf("codec: time %q is not RFC3339 or unix seconds", t)
		case json.Number:
			i, err := t.Int64()
			if err != nil {
				return nil, fmt.Errorf("codec: time: %w", err)
			}
			return i, nil
		}
		return nil, fmt.Errorf("codec: want time, got %T", v)
	case "int-ptr", "int64-ptr":
		n, err := jsonNumber(v)
		if err != nil {
			return nil, err
		}
		i, err := n.Int64()
		if err != nil {
			return nil, fmt.Errorf("codec: %s is not an integer: %w", typ, err)
		}
		return &i, nil
	case "float":
		n, err := jsonNumber(v)
		if err != nil {
			return nil, err
		}
		f, err := n.Float64()
		if err != nil {
			return nil, fmt.Errorf("codec: float: %w", err)
		}
		return f, nil
	case "float-ptr":
		n, err := jsonNumber(v)
		if err != nil {
			return nil, err
		}
		f, err := n.Float64()
		if err != nil {
			return nil, fmt.Errorf("codec: float-ptr: %w", err)
		}
		return &f, nil
	case "bool":
		switch t := v.(type) {
		case bool:
			return t, nil
		case json.Number: // some pools send 0/1
			n, err := t.Int64()
			if err != nil {
				return nil, fmt.Errorf("codec: bool: %w", err)
			}
			return n != 0, nil
		}
		return nil, fmt.Errorf("codec: want bool, got %T", v)
	case "bool-ptr":
		switch t := v.(type) {
		case bool:
			return &t, nil
		case json.Number: // some pools send 0/1
			n, err := t.Int64()
			if err != nil {
				return nil, fmt.Errorf("codec: bool: %w", err)
			}
			b := n != 0
			return &b, nil
		}
		return nil, fmt.Errorf("codec: want bool, got %T", v)
	case "unixsec", "unixms":
		n, err := jsonNumber(v)
		if err != nil {
			return nil, err
		}
		i, err := n.Int64()
		if err != nil {
			return nil, fmt.Errorf("codec: %s is not an integer: %w", typ, err)
		}
		if typ == "unixms" {
			i /= 1000
		}
		return i, nil
	default:
		return nil, fmt.Errorf("codec: unknown type %q", typ)
	}
}

func jsonNumber(v any) (json.Number, error) {
	switch n := v.(type) {
	case json.Number:
		return n, nil
	case int:
		return json.Number(strconv.Itoa(n)), nil
	case int64:
		return json.Number(strconv.FormatInt(n, 10)), nil
	case float64:
		return json.Number(strconv.FormatFloat(n, 'f', -1, 64)), nil
	}
	return "", fmt.Errorf("codec: want number, got %T", v)
}

// specValue runs one FieldSpec against an upstream leaf: enums, splits,
// defaults and empty-as-null included. missing reports the leaf was absent
// (the caller decides between Default and skipping the field).
func specValue(spec FieldSpec, raw any) (value any, missing bool, err error) {
	if spec.Const != nil {
		// the const skips the leaf entirely, so its conversion runs here: a
		// declared {"const": 2} must reach the Row as int64, not json.Number
		out, cerr := coerce(spec.Const, spec.Type)
		if cerr != nil {
			return nil, false, fmt.Errorf("const %v: %w", spec.Const, cerr)
		}
		return applyScale(out, spec), false, nil
	}
	// specDefault coerces and scales the declared default, ready for the Row;
	// has=false when the spec declares none.
	specDefault := func() (any, bool, error) {
		if spec.Default == nil {
			return nil, false, nil
		}
		out, derr := coerce(spec.Default, spec.Type)
		if derr != nil {
			return nil, false, fmt.Errorf("default %v: %w", spec.Default, derr)
		}
		return applyScale(out, spec), true, nil
	}
	if raw == nil {
		// absent leaf, or explicit null — same treatment
		out, has, derr := specDefault()
		if derr != nil {
			return nil, false, derr
		}
		if !has {
			return nil, true, nil
		}
		return out, false, nil
	}
	if len(spec.Enum) > 0 {
		key, ok := rawToKey(raw)
		if !ok {
			return nil, true, nil
		}
		out, ok := spec.Enum[key]
		if !ok {
			out, has, derr := specDefault()
			if derr != nil {
				return nil, false, derr
			}
			if !has {
				return nil, false, fmt.Errorf("codec: enum has no entry for %q", key)
			}
			return out, false, nil
		}
		return out, false, nil
	}
	if spec.Split != "" {
		s, ok := raw.(string)
		if !ok {
			return nil, false, fmt.Errorf("codec: want string to split, got %T", raw)
		}
		if spec.Trim {
			s = strings.TrimSpace(s)
		}
		parts := strings.Split(s, spec.Split)
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if spec.Trim {
				p = strings.TrimSpace(p)
			}
			if p != "" {
				out = append(out, p)
			}
		}
		return out, false, nil
	}
	v, err := coerce(raw, spec.Type)
	if err != nil {
		return nil, false, err
	}
	if v == nil {
		// coerce folded the leaf to nil (e.g. a *-ptr type): treat as absent
		out, has, derr := specDefault()
		if derr != nil {
			return nil, false, derr
		}
		if !has {
			return nil, true, nil
		}
		return out, false, nil
	}
	if spec.EmptyAsNull {
		if s, ok := v.(string); ok && s == "" {
			return nil, true, nil
		}
	}
	return applyScale(v, spec), false, nil
}

// applyScale is the decode multiply (small upstream unit → the internal
// counting unit, dollars → micro-dollars). The product is an integer count:
// it lands in int64 because Row's integer readers only see int64 — a float64
// residue would silently read back as 0.
func applyScale(v any, spec FieldSpec) any {
	if spec.Scale == 0 {
		return v
	}
	switch t := v.(type) {
	case int64:
		return int64(math.Round(float64(t) * spec.Scale))
	case float64:
		return int64(math.Round(t * spec.Scale))
	}
	return v
}

// Row is one decoded upstream row: canonical field name → typed value, plus
// the verbatim passthrough fields the codec kept.
type Row struct {
	Values map[string]any
	Extra  json.RawMessage
}

// Str reads a string field, empty when absent.
func (r Row) Str(k string) string {
	if r.Values == nil {
		return ""
	}
	s, _ := r.Values[k].(string)
	return s
}

// OptStr reads an optional string field: nil when absent or explicitly null
// (empty-as-null already folded them at decode time).
func (r Row) OptStr(k string) *string {
	if r.Values == nil {
		return nil
	}
	switch v := r.Values[k].(type) {
	case nil:
		return nil
	case string:
		return &v
	default:
		return nil
	}
}

// Int64 reads an integer field, zero when absent.
func (r Row) Int64(k string) int64 {
	if r.Values == nil {
		return 0
	}
	switch v := r.Values[k].(type) {
	case int64:
		return v
	case *int64:
		if v != nil {
			return *v
		}
	}
	return 0
}

// OptInt64 reads an optional integer field.
func (r Row) OptInt64(k string) *int64 {
	if r.Values == nil {
		return nil
	}
	switch v := r.Values[k].(type) {
	case nil:
		return nil
	case int64:
		return &v
	case *int64:
		return v
	}
	return nil
}

// Float reads a float field, zero when absent.
func (r Row) Float(k string) float64 {
	if r.Values == nil {
		return 0
	}
	switch v := r.Values[k].(type) {
	case float64:
		return v
	case *float64:
		if v != nil {
			return *v
		}
	}
	return 0
}

// OptFloat reads an optional float field.
func (r Row) OptFloat(k string) *float64 {
	if r.Values == nil {
		return nil
	}
	switch v := r.Values[k].(type) {
	case nil:
		return nil
	case float64:
		return &v
	case *float64:
		return v
	}
	return nil
}

// Bool reads a bool field; pointer-typed values dereference with a false
// when nil.
func (r Row) Bool(k string) bool {
	if r.Values == nil {
		return false
	}
	switch v := r.Values[k].(type) {
	case bool:
		return v
	case *bool:
		if v != nil {
			return *v
		}
	}
	return false
}

// OptBool reads an optional bool field.
func (r Row) OptBool(k string) *bool {
	if r.Values == nil {
		return nil
	}
	switch v := r.Values[k].(type) {
	case nil:
		return nil
	case bool:
		return &v
	case *bool:
		return v
	}
	return nil
}

// Strs reads a string-slice field, nil when absent.
func (r Row) Strs(k string) []string {
	if r.Values == nil {
		return nil
	}
	v, _ := r.Values[k].([]string)
	return v
}

// Float reads a float field leniently from any numeric representation.
func rowFloat(v any) float64 {
	switch t := v.(type) {
	case json.Number:
		f, _ := t.Float64()
		return f
	case float64:
		return t
	case int64:
		return float64(t)
	}
	return 0
}
