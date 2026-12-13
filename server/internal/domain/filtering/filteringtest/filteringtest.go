package filteringtest

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iamtelescope/flyql/golang/v2/flyqltype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/iamtelescope/telescope/internal/domain/filtering"
)

const timestampName = "google.protobuf.Timestamp"

func lookup(md protoreflect.MessageDescriptor, name string) (protoreflect.FieldDescriptor, bool) {
	parts := strings.Split(name, ".")
	for i, part := range parts {
		fd := md.Fields().ByName(protoreflect.Name(part))
		if fd == nil {
			return nil, false
		}
		if i == len(parts)-1 {
			return fd, true
		}
		if fd.Kind() != protoreflect.MessageKind || fd.IsList() || fd.IsMap() {
			return nil, false
		}
		md = fd.Message()
	}
	return nil, false
}

func compatible(f filtering.Field, fd protoreflect.FieldDescriptor) error {
	if fd.IsList() || fd.IsMap() {
		if f.Scalar() {
			return fmt.Errorf("is a list or map in the proto, a %s in the filter", f.FlyQLType())
		}
		return nil
	}
	t := f.FlyQLType()
	switch fd.Kind() {
	case protoreflect.StringKind:
		if t != flyqltype.String || f.Values != nil {
			return fmt.Errorf("is a string in the proto, a %s in the filter", t)
		}
	case protoreflect.EnumKind:
		if f.Values == nil {
			return fmt.Errorf("is an enum in the proto but the filter has no values for it")
		}
		var want []string
		values := fd.Enum().Values()
		for i := range values.Len() {
			if v := values.Get(i); v.Number() != 0 {
				want = append(want, string(v.Name()))
			}
		}
		slices.Sort(want)
		if got := f.EnumValues(); !slices.Equal(got, want) {
			return fmt.Errorf("enum values %v, the proto has %v", got, want)
		}
	case protoreflect.Int32Kind, protoreflect.Int64Kind, protoreflect.Sint32Kind, protoreflect.Sint64Kind,
		protoreflect.Uint32Kind, protoreflect.Uint64Kind, protoreflect.Fixed32Kind, protoreflect.Fixed64Kind:
		if t != flyqltype.Int {
			return fmt.Errorf("is an integer in the proto, a %s in the filter", t)
		}
	case protoreflect.BoolKind:
		if t != flyqltype.Bool {
			return fmt.Errorf("is a bool in the proto, a %s in the filter", t)
		}
	case protoreflect.MessageKind:
		if fd.Message().FullName() == timestampName {
			if t != flyqltype.Date && t != flyqltype.DateTime {
				return fmt.Errorf("is a Timestamp in the proto, a %s in the filter", t)
			}
			return nil
		}
		if f.Scalar() {
			return fmt.Errorf("is a message in the proto, a %s in the filter", t)
		}
	default:
		return fmt.Errorf("has a proto kind %s the filter does not handle", fd.Kind())
	}
	return nil
}

func MatchesProto(t *testing.T, set *filtering.Set, msg proto.Message, notFilterable ...string) {
	t.Helper()
	md := msg.ProtoReflect().Descriptor()
	covered := map[string]bool{}
	for _, f := range set.Fields() {
		fd, ok := lookup(md, f.Name)
		if !assert.True(t, ok, "filter field %s is not a field of %s", f.Name, md.FullName()) {
			continue
		}
		assert.NoError(t, compatible(f, fd), "filter field %s", f.Name)
		covered[strings.SplitN(f.Name, ".", 2)[0]] = true
	}
	fields := md.Fields()
	for i := range fields.Len() {
		name := string(fields.Get(i).Name())
		if slices.Contains(notFilterable, name) {
			assert.False(t, covered[name], "%s is both filterable and listed as not", name)
			continue
		}
		assert.True(t, covered[name], "%s.%s is neither filterable nor listed as not filterable", md.FullName(), name)
	}
}

func Literal(msg proto.Message, name string) (string, bool) {
	m := msg.ProtoReflect()
	parts := strings.Split(name, ".")
	for _, part := range parts[:len(parts)-1] {
		fd := m.Descriptor().Fields().ByName(protoreflect.Name(part))
		if fd == nil || fd.Kind() != protoreflect.MessageKind || !m.Has(fd) {
			return "", false
		}
		m = m.Get(fd).Message()
	}
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(parts[len(parts)-1]))
	if fd == nil || fd.IsList() || fd.IsMap() || (fd.HasPresence() && !m.Has(fd)) {
		return "", false
	}
	v := m.Get(fd)
	switch fd.Kind() {
	case protoreflect.StringKind:
		return strconv.Quote(v.String()), true
	case protoreflect.EnumKind:
		ev := fd.Enum().Values().ByNumber(v.Enum())
		if ev == nil || v.Enum() == 0 {
			return "", false
		}
		return strconv.Quote(string(ev.Name())), true
	case protoreflect.Int32Kind, protoreflect.Int64Kind, protoreflect.Sint32Kind, protoreflect.Sint64Kind:
		return strconv.FormatInt(v.Int(), 10), true
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind:
		return strconv.FormatUint(v.Uint(), 10), true
	case protoreflect.BoolKind:
		return strconv.FormatBool(v.Bool()), true
	case protoreflect.MessageKind:
		if fd.Message().FullName() != timestampName || !m.Has(fd) {
			return "", false
		}
		ts, ok := v.Message().Interface().(*timestamppb.Timestamp)
		if !ok {
			return "", false
		}
		return strconv.Quote(ts.AsTime().UTC().Format(time.RFC3339Nano)), true
	}
	return "", false
}

func FindsByEveryField[T proto.Message](t *testing.T, set *filtering.Set, item T, list func(filter string) ([]T, error), same func(a, b T) bool, skip ...string) {
	t.Helper()
	for _, f := range set.Fields() {
		if !f.Scalar() || slices.Contains(skip, f.Name) {
			continue
		}
		lit, ok := Literal(item, f.Name)
		if !ok {
			continue
		}
		filter := f.Name + " = " + lit
		got, err := list(filter)
		if !assert.NoError(t, err, filter) {
			continue
		}
		found := slices.ContainsFunc(got, func(g T) bool { return same(g, item) })
		assert.True(t, found, "%s does not find the item it was read from", filter)
	}
	require.NotEmpty(t, set.Fields())
}
