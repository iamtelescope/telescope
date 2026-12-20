package grpcapi

import (
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/iamtelescope/telescope/internal/domain/filtering"
)

func protoRecord(msg proto.Message) map[string]any {
	m := msg.ProtoReflect()
	out := map[string]any{}
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.HasPresence() && !m.Has(fd) {
			continue
		}
		v := m.Get(fd)
		switch {
		case fd.IsMap():
		case fd.IsList():
			list := v.List()
			items := make([]any, 0, list.Len())
			for j := range list.Len() {
				items = append(items, protoValue(fd, list.Get(j)))
			}
			out[string(fd.Name())] = items
		default:
			out[string(fd.Name())] = protoValue(fd, v)
		}
	}
	return out
}

func protoValue(fd protoreflect.FieldDescriptor, v protoreflect.Value) any {
	switch fd.Kind() {
	case protoreflect.EnumKind:
		if ev := fd.Enum().Values().ByNumber(v.Enum()); ev != nil {
			return string(ev.Name())
		}
		return int64(v.Enum())
	case protoreflect.Int32Kind, protoreflect.Int64Kind, protoreflect.Sint32Kind, protoreflect.Sint64Kind, protoreflect.Sfixed32Kind, protoreflect.Sfixed64Kind:
		return v.Int()
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind, protoreflect.Fixed32Kind, protoreflect.Fixed64Kind:
		return int64(v.Uint())
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return v.Float()
	case protoreflect.BoolKind:
		return v.Bool()
	case protoreflect.StringKind:
		return v.String()
	case protoreflect.MessageKind:
		if ts, ok := v.Message().Interface().(*timestamppb.Timestamp); ok {
			return ts.AsTime()
		}
		return protoRecord(v.Message().Interface())
	}
	return nil
}

func keepInMemory[T proto.Message](set *filtering.Set, filter, orderBy string, items []T) ([]T, error) {
	records := make([]map[string]any, len(items))
	for i, it := range items {
		records[i] = protoRecord(it)
	}
	keep, err := set.Keep(filter, orderBy, records)
	if err != nil {
		return nil, err
	}
	out := make([]T, len(keep))
	for i, k := range keep {
		out[i] = items[k]
	}
	return out, nil
}

func sortedPermissions(perms []string) []string {
	out := slices.Clone(perms)
	slices.Sort(out)
	return slices.Compact(out)
}
