package cmd

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

func resolve(md protoreflect.MessageDescriptor, path string) ([]protoreflect.FieldDescriptor, error) {
	var chain []protoreflect.FieldDescriptor
	parts := strings.Split(path, ".")
	for i, name := range parts {
		if md == nil {
			return nil, fmt.Errorf("%s: %s is not a message", path, parts[i-1])
		}
		fd := md.Fields().ByName(protoreflect.Name(name))
		if fd == nil {
			return nil, fmt.Errorf("%s: %s has no field %s", path, md.FullName(), name)
		}
		chain = append(chain, fd)
		md = nil
		if fd.Kind() == protoreflect.MessageKind && !fd.IsList() && !fd.IsMap() {
			md = fd.Message()
		}
	}
	return chain, nil
}

func resolveOneof(md protoreflect.MessageDescriptor, path string) (protoreflect.OneofDescriptor, error) {
	parent, name := "", path
	if i := strings.LastIndex(path, "."); i >= 0 {
		parent, name = path[:i], path[i+1:]
	}
	if parent != "" {
		chain, err := resolve(md, parent)
		if err != nil {
			return nil, err
		}
		last := chain[len(chain)-1]
		if last.Kind() != protoreflect.MessageKind {
			return nil, fmt.Errorf("%s is not a message", parent)
		}
		md = last.Message()
	}
	od := md.Oneofs().ByName(protoreflect.Name(name))
	if od == nil || od.IsSynthetic() {
		return nil, fmt.Errorf("%s: %s has no oneof %s", path, md.FullName(), name)
	}
	return od, nil
}

func branchNames(od protoreflect.OneofDescriptor) []string {
	out := make([]string, od.Fields().Len())
	for i := range od.Fields().Len() {
		out[i] = strings.ReplaceAll(string(od.Fields().Get(i).Name()), "_", "-")
	}
	return out
}

func mutableParent(m protoreflect.Message, chain []protoreflect.FieldDescriptor) protoreflect.Message {
	for _, fd := range chain[:len(chain)-1] {
		m = m.Mutable(fd).Message()
	}
	return m
}

func valueType(fd protoreflect.FieldDescriptor) string {
	if fd.IsMap() {
		return "map"
	}
	base := scalarType(fd)
	if fd.IsList() {
		return base + "s"
	}
	return base
}

func scalarType(fd protoreflect.FieldDescriptor) string {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return "bool"
	case protoreflect.Int32Kind, protoreflect.Int64Kind, protoreflect.Uint32Kind, protoreflect.Uint64Kind,
		protoreflect.Sint32Kind, protoreflect.Sint64Kind, protoreflect.Fixed32Kind, protoreflect.Fixed64Kind,
		protoreflect.Sfixed32Kind, protoreflect.Sfixed64Kind:
		return "int"
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return "float"
	case protoreflect.EnumKind:
		return "enum"
	case protoreflect.MessageKind:
		switch fd.Message().FullName() {
		case "google.protobuf.Duration":
			return "duration"
		case "google.protobuf.Timestamp":
			return "time"
		case "telescope.v1.Resource":
			return "resource"
		case "telescope.v1.Subject":
			return "subject"
		case "telescope.v1.RateLimit":
			return "rate"
		case "telescope.v1.TokenScope":
			return "scope"
		}
		return "message"
	}
	return "string"
}

func valueHelp(fd protoreflect.FieldDescriptor) string {
	if fd.IsMap() {
		return "KEY=VALUE; repeat the flag for more"
	}
	switch scalarType(fd) {
	case "enum":
		return "one of " + strings.Join(rpc.EnumNames(fd.Enum()), ", ")
	case "duration":
		return "a duration such as 30s, 5m or 1h30m"
	case "time":
		return "RFC 3339 time, now-1h, or a duration from now such as 720h"
	case "resource":
		return "kind/name: source/NAME, connection/NAME, service-account/NAME, or global"
	case "subject":
		return "kind/name: user/NAME, group/NAME or service-account/NAME"
	case "rate":
		return "REQUESTS/PERIOD, such as 100/1m"
	case "scope":
		return "KIND[/NAME]:PERMISSION[,PERMISSION...], such as source/prod:source_read; repeat the flag for more"
	}
	if fd.IsList() {
		return "separated by commas, or repeat the flag"
	}
	return ""
}

func setValue(parent protoreflect.Message, fd protoreflect.FieldDescriptor, raw []string) error {
	if fd.IsMap() {
		if fd.MapKey().Kind() != protoreflect.StringKind || fd.MapValue().Kind() != protoreflect.StringKind {
			return fmt.Errorf("%s is not a map of text", fd.Name())
		}
		entries := parent.Mutable(fd).Map()
		for _, r := range raw {
			key, value, ok := strings.Cut(r, "=")
			if !ok || strings.TrimSpace(key) == "" {
				return fmt.Errorf("%q is not KEY=VALUE", r)
			}
			entries.Set(protoreflect.ValueOfString(strings.TrimSpace(key)).MapKey(), protoreflect.ValueOfString(value))
		}
		return nil
	}
	if fd.IsList() {
		list := parent.Mutable(fd).List()
		list.Truncate(0)
		for _, r := range raw {
			items := []string{r}
			if fd.Kind() != protoreflect.MessageKind {
				items = splitList(r)
			}
			for _, item := range items {
				if fd.Kind() == protoreflect.MessageKind {
					el := list.NewElement()
					if err := setMessage(el.Message(), fd.Message(), item); err != nil {
						return err
					}
					list.Append(el)
					continue
				}
				v, err := scalar(fd, item)
				if err != nil {
					return err
				}
				list.Append(v)
			}
		}
		return nil
	}
	text := ""
	if len(raw) > 0 {
		text = raw[len(raw)-1]
	}
	if fd.Kind() == protoreflect.MessageKind {
		return setMessage(parent.Mutable(fd).Message(), fd.Message(), text)
	}
	v, err := scalar(fd, text)
	if err != nil {
		return err
	}
	parent.Set(fd, v)
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func scalar(fd protoreflect.FieldDescriptor, text string) (protoreflect.Value, error) {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(text), nil
	case protoreflect.BoolKind:
		b, err := strconv.ParseBool(text)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%q is not true or false", text)
		}
		return protoreflect.ValueOfBool(b), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		n, err := strconv.ParseInt(text, 10, 32)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%q is not a whole number", text)
		}
		return protoreflect.ValueOfInt32(int32(n)), nil
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return protoreflect.Value{}, fmt.Errorf("%q is not a whole number", text)
		}
		return protoreflect.ValueOfInt64(n), nil
	case protoreflect.EnumKind:
		n, err := rpc.EnumValue(fd.Enum(), text)
		if err != nil {
			return protoreflect.Value{}, err
		}
		return protoreflect.ValueOfEnum(n), nil
	}
	return protoreflect.Value{}, fmt.Errorf("%s cannot be given as a flag", fd.Name())
}

func setMessage(m protoreflect.Message, md protoreflect.MessageDescriptor, text string) error {
	switch md.FullName() {
	case "google.protobuf.Duration":
		d, err := time.ParseDuration(text)
		if err != nil {
			return fmt.Errorf("%q is not a duration such as 30s or 1h30m", text)
		}
		setFrom(m, durationpb.New(d).ProtoReflect())
		return nil
	case "google.protobuf.Timestamp":
		t, err := parseTime(text, time.Now())
		if err != nil {
			return err
		}
		setFrom(m, timestamppb.New(t).ProtoReflect())
		return nil
	case "telescope.v1.Resource":
		return setAddress(m, text, "resource")
	case "telescope.v1.Subject":
		return setAddress(m, text, "subject")
	case "telescope.v1.RateLimit":
		n, period, ok := strings.Cut(text, "/")
		requests, err := strconv.ParseInt(strings.TrimSpace(n), 10, 32)
		if !ok || err != nil {
			return fmt.Errorf("%q is not REQUESTS/PERIOD, such as 100/1m", text)
		}
		d, err := time.ParseDuration(strings.TrimSpace(period))
		if err != nil {
			return fmt.Errorf("%q is not REQUESTS/PERIOD, such as 100/1m", text)
		}
		m.Set(md.Fields().ByName("requests"), protoreflect.ValueOfInt32(int32(requests)))
		setFrom(m.Mutable(md.Fields().ByName("period")).Message(), durationpb.New(d).ProtoReflect())
		return nil
	case "telescope.v1.TokenScope":
		target, perms, ok := strings.Cut(text, ":")
		if !ok || strings.TrimSpace(perms) == "" {
			return fmt.Errorf("%q is not KIND[/NAME]:PERMISSION[,PERMISSION...]", text)
		}
		kind, name, _ := strings.Cut(target, "/")
		n, err := rpc.EnumValue(md.Fields().ByName("kind").Enum(), kind)
		if err != nil {
			return fmt.Errorf("scope %q: %v", text, err)
		}
		m.Set(md.Fields().ByName("kind"), protoreflect.ValueOfEnum(n))
		m.Set(md.Fields().ByName("name"), protoreflect.ValueOfString(name))
		list := m.Mutable(md.Fields().ByName("permissions")).List()
		for _, p := range splitList(perms) {
			list.Append(protoreflect.ValueOfString(p))
		}
		return nil
	}
	return fmt.Errorf("%s cannot be given as a flag; use -f", md.FullName())
}

func setAddress(m protoreflect.Message, text, what string) error {
	md := m.Descriptor()
	kind, name, _ := strings.Cut(strings.TrimSpace(text), "/")
	n, err := rpc.EnumValue(md.Fields().ByName("kind").Enum(), kind)
	if err != nil {
		return fmt.Errorf("%s %q: the kind %v", what, text, err)
	}
	m.Set(md.Fields().ByName("kind"), protoreflect.ValueOfEnum(n))
	m.Set(md.Fields().ByName("name"), protoreflect.ValueOfString(name))
	return nil
}

func setFrom(dst, src protoreflect.Message) {
	src.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		dst.Set(dst.Descriptor().Fields().ByNumber(fd.Number()), v)
		return true
	})
}

func parseTime(text string, now time.Time) (time.Time, error) {
	text = strings.TrimSpace(text)
	if t, err := time.Parse(time.RFC3339, text); err == nil {
		return t, nil
	}
	if text == "now" {
		return now.UTC().Truncate(time.Second), nil
	}
	rel := strings.TrimPrefix(text, "now")
	if d, err := time.ParseDuration(rel); err == nil && (d > 0 || strings.HasPrefix(rel, "-")) {
		return now.Add(d).UTC().Truncate(time.Second), nil
	}
	return time.Time{}, fmt.Errorf("%q is not an RFC 3339 time, now-1h, now+24h or a duration from now such as 720h", text)
}
