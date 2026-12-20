package cmd

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
)

var outputs = map[string]any{}

func Output(c *cobra.Command, sample any) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	key := fmt.Sprintf("%T", sample)
	outputs[key] = sample
	c.Annotations["telescope.output"] = key
	return c
}

type flagDoc struct {
	Name      string `json:"name"`
	Shorthand string `json:"shorthand,omitempty"`
	Type      string `json:"type"`
	Default   string `json:"default,omitempty"`
	Usage     string `json:"usage"`
	Global    bool   `json:"global,omitempty"`
}

type commandDoc struct {
	Command string         `json:"command"`
	Short   string         `json:"short"`
	Long    string         `json:"long,omitempty"`
	Usage   string         `json:"usage"`
	Aliases []string       `json:"aliases,omitempty"`
	Flags   []flagDoc      `json:"flags"`
	RPC     []string       `json:"rpc,omitempty"`
	Output  map[string]any `json:"output,omitempty"`
}

type commandRef struct {
	Command string `json:"command"`
	Short   string `json:"short"`
}

type indexDoc struct {
	Commands    []commandRef   `json:"commands"`
	GlobalFlags []flagDoc      `json:"global_flags"`
	ExitCodes   map[string]int `json:"exit_codes"`
	ErrorCodes  []string       `json:"error_codes"`
	Envelope    map[string]any `json:"envelope"`
}

func newSchema(s *State, root *cobra.Command) *cobra.Command {
	c := &cobra.Command{
		Use:   "schema [command...]",
		Short: "Describe the commands, flags, output and error codes, without a server",
		Long:  "With no arguments, list every command with the global flags, the exit codes, the error codes and the envelope. With a command path, such as `schema version`, describe that command: its flags, the RPCs it calls and the JSON Schema of its data.",
	}
	c.RunE = s.Run(func(_ *cobra.Command, args []string) (output.Result, error) {
		if len(args) == 0 {
			return output.Result{Data: index(root)}, nil
		}
		target, rest, err := root.Find(args)
		if err != nil || len(rest) > 0 || target == root {
			return output.Result{}, errs.Usage(fmt.Sprintf("%q is not a command of telescopectl.", strings.Join(args, " "))).
				WithNext([]string{"telescopectl", "schema"})
		}
		return output.Result{Data: describe(target)}, nil
	})
	return c
}

func index(root *cobra.Command) indexDoc {
	doc := indexDoc{
		GlobalFlags: flagDocs(root.PersistentFlags(), true),
		ExitCodes: map[string]int{
			"ok": errs.ExitOK, "error": errs.ExitError, "usage": errs.ExitUsage, "different": errs.ExitDifferent,
			"login_required": errs.ExitLogin, "confirmation_required": errs.ExitConfirmation,
		},
		ErrorCodes: ErrorCodes(),
		Envelope: map[string]any{
			"type":     "object",
			"required": []string{"next"},
			"properties": map[string]any{
				"data":  map[string]any{"description": "The result; see each command's output."},
				"error": jsonSchema(reflect.TypeOf(output.Error{}), map[reflect.Type]bool{}),
				"next":  map[string]any{"type": "array", "items": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
			},
		},
	}
	walk(root, func(c *cobra.Command) {
		if c == root {
			return
		}
		doc.Commands = append(doc.Commands, commandRef{Command: c.CommandPath(), Short: c.Short})
	})
	return doc
}

func walk(c *cobra.Command, fn func(*cobra.Command)) {
	if c.Hidden || c.Name() == "help" {
		return
	}
	fn(c)
	for _, sub := range c.Commands() {
		walk(sub, fn)
	}
}

func describe(c *cobra.Command) commandDoc {
	doc := commandDoc{
		Command: c.CommandPath(),
		Short:   c.Short,
		Long:    c.Long,
		Usage:   c.UseLine(),
		Aliases: c.Aliases,
		Flags:   flagDocs(c.LocalNonPersistentFlags(), false),
	}
	if doc.Flags == nil {
		doc.Flags = []flagDoc{}
	}
	if rpc := c.Annotations[annotationRPC]; rpc != "" {
		doc.RPC = strings.Split(rpc, ",")
	}
	if sample, ok := outputs[c.Annotations["telescope.output"]]; ok {
		doc.Output = jsonSchema(reflect.TypeOf(sample), map[reflect.Type]bool{})
	}
	return doc
}

func flagDocs(fs *pflag.FlagSet, global bool) []flagDoc {
	var out []flagDoc
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		out = append(out, flagDoc{Name: f.Name, Shorthand: f.Shorthand, Type: f.Value.Type(), Default: f.DefValue, Usage: f.Usage, Global: global})
	})
	slices.SortFunc(out, func(a, b flagDoc) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func ErrorCodes() []string {
	set := map[string]bool{
		errs.CodeUsage: true, errs.CodeLoginRequired: true, errs.CodeConfirmationRequired: true,
		errs.CodeConfig: true, errs.CodeCanceled: true, errs.CodeInternal: true, errs.CodeServerTooOld: true,
		errs.CodeKeychain: true, errs.CodeSignInFailed: true,
	}
	for c := codes.OK + 1; c <= codes.Unauthenticated; c++ {
		set[errs.CodeOf(c)] = true
	}
	values := telescopev1.ErrorReason(0).Descriptor().Values()
	for i := range values.Len() {
		if n := values.Get(i).Number(); n != 0 {
			set[strings.ToLower(string(values.Get(i).Name()))] = true
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

var protoMessage = reflect.TypeOf((*proto.Message)(nil)).Elem()

func jsonSchema(t reflect.Type, seen map[reflect.Type]bool) map[string]any {
	if t.Implements(protoMessage) {
		return protoSchema(reflect.New(t.Elem()).Interface().(proto.Message).ProtoReflect().Descriptor(), map[protoreflect.FullName]bool{})
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": jsonSchema(t.Elem(), seen)}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": jsonSchema(t.Elem(), seen)}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		if seen[t] {
			return map[string]any{"type": "object"}
		}
		seen[t] = true
		defer delete(seen, t)
		props := map[string]any{}
		var required []string
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			props[name] = jsonSchema(f.Type, seen)
			if !strings.Contains(opts, "omitempty") && f.Type.Kind() != reflect.Pointer {
				required = append(required, name)
			}
		}
		out := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			out["required"] = required
		}
		return out
	}
	return map[string]any{}
}

func protoSchema(md protoreflect.MessageDescriptor, seen map[protoreflect.FullName]bool) map[string]any {
	switch md.FullName() {
	case "google.protobuf.Timestamp":
		return map[string]any{"type": "string", "format": "date-time"}
	case "google.protobuf.Duration":
		return map[string]any{"type": "string", "pattern": "^-?[0-9]+(\\.[0-9]+)?s$"}
	case "google.protobuf.FieldMask":
		return map[string]any{"type": "string"}
	case "google.protobuf.Struct":
		return map[string]any{"type": "object"}
	case "google.protobuf.Value":
		return map[string]any{}
	}
	if seen[md.FullName()] {
		return map[string]any{"type": "object", "description": string(md.FullName())}
	}
	seen[md.FullName()] = true
	defer delete(seen, md.FullName())
	props := map[string]any{}
	fields := md.Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		props[string(f.Name())] = protoField(f, seen)
	}
	return map[string]any{"type": "object", "description": string(md.FullName()), "properties": props}
}

func protoField(f protoreflect.FieldDescriptor, seen map[protoreflect.FullName]bool) map[string]any {
	if f.IsMap() {
		return map[string]any{"type": "object", "additionalProperties": protoScalar(f.MapValue(), seen)}
	}
	item := protoScalar(f, seen)
	if f.IsList() {
		return map[string]any{"type": "array", "items": item}
	}
	return item
}

func protoScalar(f protoreflect.FieldDescriptor, seen map[protoreflect.FullName]bool) map[string]any {
	switch f.Kind() {
	case protoreflect.BoolKind:
		return map[string]any{"type": "boolean"}
	case protoreflect.StringKind:
		return map[string]any{"type": "string"}
	case protoreflect.BytesKind:
		return map[string]any{"type": "string", "contentEncoding": "base64"}
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind, protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return map[string]any{"type": "integer"}
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind, protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return map[string]any{"type": "string", "pattern": "^-?[0-9]+$", "description": "a 64-bit integer, as a string"}
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return map[string]any{"type": "number"}
	case protoreflect.EnumKind:
		values := f.Enum().Values()
		names := make([]string, values.Len())
		for i := range values.Len() {
			names[i] = string(values.Get(i).Name())
		}
		return map[string]any{"type": "string", "enum": names}
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return protoSchema(f.Message(), seen)
	}
	return map[string]any{}
}
