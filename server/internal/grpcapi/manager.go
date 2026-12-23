package grpcapi

import (
	"slices"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type masked interface {
	GetUpdateMask() *fieldmaskpb.FieldMask
}

func leavesMaskOut(req any) bool {
	m, ok := req.(masked)
	return ok && len(m.GetUpdateMask().GetPaths()) == 0
}

type labeled interface {
	GetManager() string
	ProtoReflect() protoreflect.Message
}

func sentManager(m labeled) *string {
	msg := m.ProtoReflect()
	if !msg.IsValid() {
		return nil
	}
	fd := msg.Descriptor().Fields().ByName("manager")
	if fd == nil || !msg.Has(fd) {
		return nil
	}
	v := m.GetManager()
	return &v
}

func managerSent(m labeled, covers func(string) bool) *string {
	v := sentManager(m)
	if covers == nil {
		return v
	}
	if !covers("manager") {
		return nil
	}
	if v == nil {
		return new(string)
	}
	return v
}

func managerInMask(m labeled, paths []string) *string {
	if len(paths) == 0 {
		return managerSent(m, nil)
	}
	return managerSent(m, func(p string) bool { return slices.Contains(paths, p) })
}

func managerOut(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func managerOutOf(v *string) *string {
	if v == nil {
		return nil
	}
	return managerOut(*v)
}
