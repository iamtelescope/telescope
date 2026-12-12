package audit

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

const (
	MaxValueBytes   = 8 << 10
	MaxChangesBytes = 64 << 10
)

type Secret struct {
	Fingerprint string
}

func SecretOf(fingerprint string) Secret { return Secret{Fingerprint: fingerprint} }

type secretVal struct{ fp string }

type keyedList map[string]any

type change struct {
	old, new       any
	hasOld, hasNew bool
	changedSecret  bool
}

type node map[string]any

var (
	secretType = reflect.TypeOf(Secret{})
	timeType   = reflect.TypeOf(time.Time{})
	rawType    = reflect.TypeOf(json.RawMessage{})
)

func Diff(old, new any) (json.RawMessage, error) {
	a, err := normalize(reflect.ValueOf(old), "")
	if err != nil {
		return nil, err
	}
	b, err := normalize(reflect.ValueOf(new), "")
	if err != nil {
		return nil, err
	}
	var tree any
	switch {
	case a == nil && b == nil:
		return nil, nil
	case a == nil:
		tree = sided(b, false)
	case b == nil:
		tree = sided(a, true)
	default:
		tree = diffNode(a, b)
	}
	if tree == nil {
		return nil, nil
	}
	out := render(tree)
	capValues(out)
	return marshalCapped(out)
}

func normalize(v reflect.Value, key string) (any, error) {
	if !v.IsValid() {
		return nil, nil
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	switch {
	case v.Type() == secretType:
		return secretVal{fp: v.Interface().(Secret).Fingerprint}, nil
	case v.Type() == timeType:
		return v.Interface().(time.Time).UTC().Format(time.RFC3339Nano), nil
	case v.Type() == rawType:
		raw := v.Interface().(json.RawMessage)
		if len(raw) == 0 {
			return nil, nil
		}
		var generic any
		if err := json.Unmarshal(raw, &generic); err != nil {
			return nil, fmt.Errorf("audit: decode raw JSON: %w", err)
		}
		return normalize(reflect.ValueOf(generic), key)
	}
	switch v.Kind() {
	case reflect.Struct:
		out := node{}
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name, skip := jsonName(f)
			if skip {
				continue
			}
			elemKey := ""
			if tag, ok := f.Tag.Lookup("audit"); ok && strings.HasPrefix(tag, "key=") {
				elemKey = strings.TrimPrefix(tag, "key=")
			}
			val, err := normalize(v.Field(i), elemKey)
			if err != nil {
				return nil, err
			}
			out[name] = val
		}
		return out, nil
	case reflect.Map:
		out := node{}
		iter := v.MapRange()
		for iter.Next() {
			val, err := normalize(iter.Value(), "")
			if err != nil {
				return nil, err
			}
			out[fmt.Sprint(iter.Key().Interface())] = val
		}
		return out, nil
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return []any{}, nil
		}
		items := make([]any, v.Len())
		for i := range items {
			val, err := normalize(v.Index(i), "")
			if err != nil {
				return nil, err
			}
			items[i] = val
		}
		if key == "" {
			return items, nil
		}
		keyed := keyedList{}
		for _, item := range items {
			m, ok := item.(node)
			if !ok {
				return items, nil
			}
			k := fmt.Sprint(m[key])
			if _, dup := keyed[k]; dup {
				return items, nil
			}
			keyed[k] = item
		}
		return keyed, nil
	default:
		return v.Interface(), nil
	}
}

func jsonName(f reflect.StructField) (string, bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", true
	}
	name := strings.Split(tag, ",")[0]
	if name == "" {
		name = f.Name
	}
	return name, false
}

func sided(v any, isOld bool) any {
	m, ok := asMap(v)
	if !ok {
		if isOld {
			return &change{old: v, hasOld: true}
		}
		return &change{new: v, hasNew: true}
	}
	out := node{}
	for k, item := range m {
		if item == nil {
			continue
		}
		if isOld {
			out[k] = &change{old: item, hasOld: true}
		} else {
			out[k] = &change{new: item, hasNew: true}
		}
	}
	return out
}

func asMap(v any) (map[string]any, bool) {
	switch m := v.(type) {
	case node:
		return m, true
	case keyedList:
		return m, true
	}
	return nil, false
}

func diffNode(a, b any) any {
	if sa, ok := a.(secretVal); ok {
		if sb, ok := b.(secretVal); ok {
			if sa.fp == sb.fp {
				return nil
			}
			return &change{changedSecret: true}
		}
	}
	ma, okA := asMap(a)
	mb, okB := asMap(b)
	if okA && okB && reflect.TypeOf(a) == reflect.TypeOf(b) {
		out := node{}
		for k, va := range ma {
			vb, ok := mb[k]
			if !ok {
				out[k] = &change{old: va, hasOld: true}
				continue
			}
			if d := diffNode(va, vb); d != nil {
				out[k] = d
			}
		}
		for k, vb := range mb {
			if _, ok := ma[k]; !ok {
				out[k] = &change{new: vb, hasNew: true}
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	if equalValues(a, b) {
		return nil
	}
	return &change{old: a, new: b, hasOld: true, hasNew: true}
}

func equalValues(a, b any) bool {
	ja, errA := json.Marshal(renderValue(a))
	jb, errB := json.Marshal(renderValue(b))
	return errA == nil && errB == nil && bytes.Equal(ja, jb)
}

func renderValue(v any) any {
	switch t := v.(type) {
	case secretVal:
		return map[string]any{"set": t.fp != ""}
	case node:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = renderValue(item)
		}
		return out
	case keyedList:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = renderValue(item)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = renderValue(item)
		}
		return out
	}
	return v
}

func render(v any) any {
	switch t := v.(type) {
	case *change:
		if t.changedSecret {
			return map[string]any{"changed": true}
		}
		out := map[string]any{}
		if t.hasOld {
			out["old"] = renderValue(t.old)
		}
		if t.hasNew {
			out["new"] = renderValue(t.new)
		}
		return out
	case node:
		out := make(map[string]any, len(t))
		for k, item := range t {
			out[k] = render(item)
		}
		return out
	}
	return v
}

type leaf struct {
	holder map[string]any
	key    string
	size   int
}

func collectLeaves(v any, out *[]leaf) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	_, hasOld := m["old"]
	_, hasNew := m["new"]
	if hasOld || hasNew {
		for _, k := range []string{"old", "new"} {
			if val, ok := m[k]; ok {
				raw, _ := json.Marshal(val)
				*out = append(*out, leaf{holder: m, key: k, size: len(raw)})
			}
		}
		return
	}
	for _, item := range m {
		collectLeaves(item, out)
	}
}

func truncated(val any) map[string]any {
	raw, _ := json.Marshal(val)
	sum := sha256.Sum256(raw)
	return map[string]any{"truncated": true, "size": len(raw), "sha256": hex.EncodeToString(sum[:])}
}

func capValues(tree any) {
	var leaves []leaf
	collectLeaves(tree, &leaves)
	for _, l := range leaves {
		if l.size > MaxValueBytes {
			l.holder[l.key] = truncated(l.holder[l.key])
		}
	}
}

func marshalCapped(tree any) (json.RawMessage, error) {
	raw, err := json.Marshal(tree)
	if err != nil {
		return nil, err
	}
	if len(raw) <= MaxChangesBytes {
		return raw, nil
	}
	var leaves []leaf
	collectLeaves(tree, &leaves)
	sort.Slice(leaves, func(i, j int) bool { return leaves[i].size > leaves[j].size })
	for _, l := range leaves {
		if m, ok := l.holder[l.key].(map[string]any); ok && m["truncated"] == true {
			continue
		}
		l.holder[l.key] = truncated(l.holder[l.key])
		if raw, err = json.Marshal(tree); err != nil {
			return nil, err
		}
		if len(raw) <= MaxChangesBytes {
			return raw, nil
		}
	}
	return raw, nil
}
