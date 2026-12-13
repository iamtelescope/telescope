package grpcapi

import (
	"slices"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

type mask []string

func (m mask) covers(path string) bool {
	for _, p := range m {
		if p == path || strings.HasPrefix(path, p+".") {
			return true
		}
	}
	return false
}

func hasBehavior(fd protoreflect.FieldDescriptor, want ...annotations.FieldBehavior) bool {
	opts, ok := fd.Options().(*descriptorpb.FieldOptions)
	if !ok || opts == nil {
		return false
	}
	behaviors, _ := proto.GetExtension(opts, annotations.E_FieldBehavior).([]annotations.FieldBehavior)
	for _, b := range behaviors {
		if slices.Contains(want, b) {
			return true
		}
	}
	return false
}

func notWritable(fd protoreflect.FieldDescriptor) bool {
	return hasBehavior(fd, annotations.FieldBehavior_OUTPUT_ONLY, annotations.FieldBehavior_IMMUTABLE)
}

func realOneof(fd protoreflect.FieldDescriptor) protoreflect.OneofDescriptor {
	od := fd.ContainingOneof()
	if od == nil || od.IsSynthetic() {
		return nil
	}
	return od
}

func descend(fd protoreflect.FieldDescriptor) bool {
	return fd.Kind() == protoreflect.MessageKind && fd.Cardinality() != protoreflect.Repeated &&
		!strings.HasPrefix(string(fd.Message().FullName()), "google.protobuf.")
}

func resolvePath(md protoreflect.MessageDescriptor, path string) ([]protoreflect.FieldDescriptor, string) {
	segments := strings.Split(path, ".")
	chain := make([]protoreflect.FieldDescriptor, 0, len(segments))
	for i, name := range segments {
		if md == nil {
			return nil, "unknown field path"
		}
		fd := md.Fields().ByName(protoreflect.Name(name))
		if fd == nil {
			return nil, "unknown field path"
		}
		if notWritable(fd) {
			return nil, "the field cannot be changed"
		}
		chain = append(chain, fd)
		md = nil
		if i < len(segments)-1 {
			if !descend(fd) {
				return nil, "unknown field path"
			}
			md = fd.Message()
		}
	}
	return chain, ""
}

func populatedPaths(m protoreflect.Message, prefix string) []string {
	var out []string
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if notWritable(fd) || !m.Has(fd) {
			continue
		}
		path := prefix + string(fd.Name())
		if descend(fd) {
			out = append(out, populatedPaths(m.Get(fd).Message(), path+".")...)
			continue
		}
		out = append(out, path)
	}
	return out
}

func sentHas(src protoreflect.Message, chain []protoreflect.FieldDescriptor) bool {
	for _, fd := range chain[:len(chain)-1] {
		src = src.Get(fd).Message()
	}
	return src.Has(chain[len(chain)-1])
}

func requestMask(request proto.Message, updateMask *fieldmaskpb.FieldMask, field string) (mask, error) {
	src := request.ProtoReflect()
	md := src.Descriptor()
	errs := map[string]string{}
	paths := updateMask.GetPaths()
	explicit := len(paths) > 0
	if !explicit {
		paths = populatedPaths(src, "")
	}
	branches := map[protoreflect.OneofDescriptor]protoreflect.FieldDescriptor{}
	for _, path := range paths {
		chain, msg := resolvePath(md, path)
		if msg != "" {
			errs["update_mask"] = joinMessage(errs["update_mask"], path+": "+msg)
			continue
		}
		if msg := checkBranches(src, chain, branches); msg != "" {
			errs["update_mask"] = joinMessage(errs["update_mask"], path+": "+msg)
			continue
		}
		if explicit && hasBehavior(chain[len(chain)-1], annotations.FieldBehavior_REQUIRED) && !sentHas(src, chain) {
			errs[field+"."+path] = "is required and cannot be cleared"
		}
	}
	if len(errs) > 0 {
		return nil, invalidArgument(errs)
	}
	return mask(paths), nil
}

func checkBranches(src protoreflect.Message, chain []protoreflect.FieldDescriptor, branches map[protoreflect.OneofDescriptor]protoreflect.FieldDescriptor) string {
	msg := src
	for _, fd := range chain {
		if od := realOneof(fd); od != nil {
			if named, ok := branches[od]; ok && named != fd {
				return "the mask already names " + string(named.Name()) + "; " + string(od.Name()) + " has one branch"
			}
			branches[od] = fd
			if msg != nil {
				if sent := msg.WhichOneof(od); sent != nil && sent != fd {
					return "the request sets " + string(sent.Name()) + ", not " + string(fd.Name())
				}
			}
		}
		if msg == nil || !descend(fd) || !msg.Has(fd) {
			msg = nil
			continue
		}
		msg = msg.Get(fd).Message()
	}
	return ""
}

func withMaskedBranches[T proto.Message](request T, m mask) T {
	out := proto.Clone(request).(T)
	for _, p := range m {
		msg := out.ProtoReflect()
		for name := range strings.SplitSeq(p, ".") {
			fd := msg.Descriptor().Fields().ByName(protoreflect.Name(name))
			if fd == nil || !descend(fd) {
				break
			}
			od := realOneof(fd)
			if od == nil {
				if !msg.Has(fd) {
					break
				}
				msg = msg.Mutable(fd).Message()
				continue
			}
			if sent := msg.WhichOneof(od); sent != nil && sent != fd {
				break
			}
			msg = msg.Mutable(fd).Message()
		}
	}
	return out
}

func joinMessage(prev, msg string) string {
	if prev == "" {
		return msg
	}
	return prev + "; " + msg
}
