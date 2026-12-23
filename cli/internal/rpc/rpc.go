package rpc

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

const Package = "telescope.v1"

type Invoker interface {
	Invoke(ctx context.Context, method string, req, reply any, opts ...grpc.CallOption) error
}

func FullName(method string) string {
	method = strings.TrimPrefix(method, "/")
	if !strings.HasPrefix(method, Package+".") {
		method = Package + "." + method
	}
	return method
}

func Method(method string) (protoreflect.MethodDescriptor, error) {
	full := FullName(method)
	service, name, ok := strings.Cut(full, "/")
	if !ok || name == "" {
		return nil, fmt.Errorf("%q is not a method; write Service/Method, for example SourceService/ListSources", method)
	}
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(service))
	if err != nil {
		return nil, fmt.Errorf("%q is not a service of the Telescope API", service)
	}
	sd, ok := d.(protoreflect.ServiceDescriptor)
	if !ok {
		return nil, fmt.Errorf("%q is not a service of the Telescope API", service)
	}
	md := sd.Methods().ByName(protoreflect.Name(name))
	if md == nil {
		return nil, fmt.Errorf("%s has no method %q", service, name)
	}
	return md, nil
}

func Methods() []protoreflect.MethodDescriptor {
	var out []protoreflect.MethodDescriptor
	protoregistry.GlobalFiles.RangeFilesByPackage(Package, func(fd protoreflect.FileDescriptor) bool {
		for i := range fd.Services().Len() {
			sd := fd.Services().Get(i)
			for j := range sd.Methods().Len() {
				out = append(out, sd.Methods().Get(j))
			}
		}
		return true
	})
	slices.SortFunc(out, func(a, b protoreflect.MethodDescriptor) int { return strings.Compare(Name(a), Name(b)) })
	return out
}

func Name(md protoreflect.MethodDescriptor) string {
	return string(md.Parent().FullName()) + "/" + string(md.Name())
}

func New(md protoreflect.MessageDescriptor) proto.Message {
	mt, err := protoregistry.GlobalTypes.FindMessageByName(md.FullName())
	if err != nil {
		panic(err)
	}
	return mt.New().Interface()
}

func Call(ctx context.Context, inv Invoker, md protoreflect.MethodDescriptor, req proto.Message) (proto.Message, error) {
	reply := New(md.Output())
	if err := inv.Invoke(ctx, "/"+Name(md), req, reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func behaviors(fd protoreflect.FieldDescriptor) []annotations.FieldBehavior {
	opts, ok := fd.Options().(*descriptorpb.FieldOptions)
	if !ok || opts == nil {
		return nil
	}
	b, _ := proto.GetExtension(opts, annotations.E_FieldBehavior).([]annotations.FieldBehavior)
	return b
}

func Has(fd protoreflect.FieldDescriptor, b annotations.FieldBehavior) bool {
	return slices.Contains(behaviors(fd), b)
}

func InputOnly(fd protoreflect.FieldDescriptor) bool {
	return Has(fd, annotations.FieldBehavior_INPUT_ONLY)
}

const ManagerField = "manager"

const IgnoreManagerField = "ignore_manager"

func OutputOnly(fd protoreflect.FieldDescriptor) bool {
	return Has(fd, annotations.FieldBehavior_OUTPUT_ONLY)
}

func OutputSecret(fd protoreflect.FieldDescriptor) bool {
	opts, ok := fd.Options().(*descriptorpb.FieldOptions)
	if !ok || opts == nil {
		return false
	}
	v, _ := proto.GetExtension(opts, telescopev1.E_OutputSecret).(bool)
	return v
}

func IssuesSecret(md protoreflect.MethodDescriptor) bool {
	opts, ok := md.Options().(*descriptorpb.MethodOptions)
	if !ok || opts == nil {
		return false
	}
	v, _ := proto.GetExtension(opts, telescopev1.E_IssuesSecret).(bool)
	return v
}

func walk(md protoreflect.MessageDescriptor, prefix string, seen map[protoreflect.FullName]bool, match func(protoreflect.FieldDescriptor) bool, out *[]string) {
	if seen[md.FullName()] || strings.HasPrefix(string(md.FullName()), "google.") {
		return
	}
	seen[md.FullName()] = true
	defer delete(seen, md.FullName())
	for i := range md.Fields().Len() {
		fd := md.Fields().Get(i)
		path := prefix + string(fd.Name())
		if match(fd) {
			*out = append(*out, path)
		}
		if fd.Kind() == protoreflect.MessageKind && !fd.IsMap() {
			walk(fd.Message(), path+".", seen, match, out)
		}
	}
}

func Paths(md protoreflect.MessageDescriptor, match func(protoreflect.FieldDescriptor) bool) []string {
	var out []string
	walk(md, "", map[protoreflect.FullName]bool{}, match, &out)
	return out
}

func InputSecretPaths(md protoreflect.MessageDescriptor) []string {
	return Paths(md, InputOnly)
}

func OutputSecretPaths(md protoreflect.MessageDescriptor) []string {
	return Paths(md, OutputSecret)
}

func visit(m protoreflect.Message, fn func(protoreflect.Message, protoreflect.FieldDescriptor)) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		fn(m, fd)
		if fd.Kind() != protoreflect.MessageKind || fd.IsMap() {
			return true
		}
		if fd.IsList() {
			l := v.List()
			for i := range l.Len() {
				visit(l.Get(i).Message(), fn)
			}
			return true
		}
		visit(v.Message(), fn)
		return true
	})
}

func Secrets(m proto.Message) []string {
	var out []string
	visit(m.ProtoReflect(), func(msg protoreflect.Message, fd protoreflect.FieldDescriptor) {
		if OutputSecret(fd) && fd.Kind() == protoreflect.StringKind && !fd.IsList() {
			if s := msg.Get(fd).String(); s != "" {
				out = append(out, s)
			}
		}
	})
	return out
}

func Redact(m proto.Message) {
	if m == nil {
		return
	}
	visit(m.ProtoReflect(), func(msg protoreflect.Message, fd protoreflect.FieldDescriptor) {
		if OutputSecret(fd) || InputOnly(fd) {
			msg.Clear(fd)
		}
	})
}

func EnumValue(ed protoreflect.EnumDescriptor, text string) (protoreflect.EnumNumber, error) {
	prefix := EnumPrefix(ed)
	want := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(text), "-", "_"))
	values := ed.Values()
	for i := range values.Len() {
		v := values.Get(i)
		if v.Number() == 0 {
			continue
		}
		name := string(v.Name())
		if name == want || name == prefix+want {
			return v.Number(), nil
		}
	}
	return 0, fmt.Errorf("%q is not one of %s", text, strings.Join(EnumNames(ed), ", "))
}

func EnumPrefix(ed protoreflect.EnumDescriptor) string {
	values := ed.Values()
	if values.Len() == 0 {
		return ""
	}
	zero := string(values.Get(0).Name())
	if p, ok := strings.CutSuffix(zero, "UNSPECIFIED"); ok {
		return p
	}
	return ""
}

func EnumNames(ed protoreflect.EnumDescriptor) []string {
	prefix := EnumPrefix(ed)
	var out []string
	values := ed.Values()
	for i := range values.Len() {
		v := values.Get(i)
		if v.Number() == 0 {
			continue
		}
		out = append(out, EnumText(prefix, string(v.Name())))
	}
	return out
}

func EnumText(prefix, name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(name, prefix)), "_", "-")
}

func EnumName(ed protoreflect.EnumDescriptor, n protoreflect.EnumNumber) string {
	v := ed.Values().ByNumber(n)
	if v == nil || n == 0 {
		return ""
	}
	return EnumText(EnumPrefix(ed), string(v.Name()))
}
