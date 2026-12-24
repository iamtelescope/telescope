package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/manifest"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

const (
	kindPlaceholder  = "{kind}"
	annotationInputs = "telescope.secret.inputs"
	annotationFields = "telescope.fields"
	annotationSecret = "telescope.secret.output"
)

type field struct {
	Flag     string
	Path     string
	Usage    string
	Kinds    []string
	Arg      bool
	Rest     bool
	Optional bool
	Select   bool
	Required bool
}

type op struct {
	Use     string
	Short   string
	Long    string
	Method  string
	Fields  []field
	Object  string
	Kind    string
	Meta    []string
	Update  bool
	Oneof   string
	Lookup  func(ctx context.Context, cl *client.Client, req protoreflect.Message) (string, error)
	View    *output.View
	Confirm func(req protoreflect.Message) string
	Secret  bool
	List    bool
	Prepare func(cmd *cobra.Command, req protoreflect.Message) error
	Pin     func(req protoreflect.Message) (drop []string, add []string)
	Shape   func(resp proto.Message) (any, error)
	Settled bool
}

type flagValue struct {
	typ    string
	values []string
	isBool bool
}

func (v *flagValue) String() string {
	return strings.Join(v.values, ",")
}

func (v *flagValue) Set(s string) error {
	v.values = append(v.values, s)
	return nil
}

func (v *flagValue) Type() string { return v.typ }

func (v *flagValue) IsBoolFlag() bool { return v.isBool }

type built struct {
	op            op
	md            protoreflect.MethodDescriptor
	values        map[string]*flagValue
	stdin         map[string]*bool
	files         map[string]*string
	file          string
	dryRun        bool
	all           bool
	show          bool
	secret        string
	allowE        []string
	allowF        []string
	limit         int
	token         string
	filter        string
	orderBy       string
	ignoreManager bool
}

func mustMethod(name string) protoreflect.MethodDescriptor {
	md, err := rpc.Method(name)
	if err != nil {
		panic(err)
	}
	return md
}

func (o op) pathFor(f field, kind string) string {
	if kind == "" && len(f.Kinds) > 0 {
		kind = f.Kinds[0]
	}
	return strings.ReplaceAll(f.Path, kindPlaceholder, kind)
}

func (o op) leaf(md protoreflect.MethodDescriptor, f field) protoreflect.FieldDescriptor {
	chain, err := resolve(md.Input(), o.pathFor(f, ""))
	if err != nil {
		panic(fmt.Sprintf("%s --%s: %v", o.Method, f.Flag, err))
	}
	return chain[len(chain)-1]
}

func useLine(o op) string {
	if strings.ContainsAny(o.Use, "<[") {
		return o.Use
	}
	use := o.Use
	for _, f := range o.Fields {
		if !f.Arg {
			continue
		}
		name := "<" + f.Flag + ">"
		if f.Rest {
			name += "..."
		}
		if f.Optional {
			name = "[" + strings.Trim(name, "<>") + "]"
		}
		use += " " + name
	}
	return use
}

func (s *State) command(o op) *cobra.Command {
	md := mustMethod(o.Method)
	b := &built{op: o, md: md, values: map[string]*flagValue{}, stdin: map[string]*bool{}, files: map[string]*string{}}
	c := &cobra.Command{Use: useLine(o), Short: o.Short, Long: o.Long}
	fs := c.Flags()
	required, total, rest := 0, 0, false
	for _, f := range o.Fields {
		if f.Arg {
			rest = rest || f.Rest
			total++
			if !f.Optional {
				required++
			}
			continue
		}
		if f.Select {
			od, err := resolveOneof(md.Input(), o.pathFor(f, ""))
			if err != nil {
				panic(fmt.Sprintf("%s --%s: %v", o.Method, f.Flag, err))
			}
			v := &flagValue{typ: "string"}
			b.values[f.Flag] = v
			fs.Var(v, f.Flag, f.Usage+" (one of "+strings.Join(branchNames(od), ", ")+")")
			continue
		}
		fd := o.leaf(md, f)
		usage := f.Usage
		if len(f.Kinds) > 0 && o.Oneof != "" {
			usage += " [" + strings.Join(f.Kinds, ", ") + "]"
		}
		if rpc.InputOnly(fd) {
			on := new(bool)
			file := new(string)
			b.stdin[f.Flag], b.files[f.Flag] = on, file
			fs.BoolVar(on, f.Flag+"-stdin", false, "Read "+f.Usage+" from stdin")
			fs.StringVar(file, f.Flag+"-file", "", "Read "+f.Usage+" from this file")
			continue
		}
		if h := valueHelp(fd); h != "" {
			usage += ": " + h
		}
		v := &flagValue{typ: valueType(fd)}
		if fd.Kind() == protoreflect.BoolKind && !fd.IsList() {
			v.isBool = true
		}
		b.values[f.Flag] = v
		fs.Var(v, f.Flag, usage)
		if v.isBool {
			fs.Lookup(f.Flag).NoOptDefVal = "true"
		}
	}
	if o.Object != "" && o.Kind != "" {
		fs.StringVarP(&b.file, "filename", "f", "", "Read the "+strings.ToLower(o.Kind)+" from a manifest file (YAML or JSON; - for stdin); flags change its fields")
		fs.StringSliceVar(&b.allowE, "allow-env", nil, "Also allow secret references to these environment variables (glob patterns), besides allow-env of the context")
		fs.StringSliceVar(&b.allowF, "allow-file", nil, "Also allow secret references to files in these directories, besides allow-file of the context")
	}
	if md.Input().Fields().ByName("validate_only") != nil {
		fs.BoolVar(&b.dryRun, "dry-run", false, "Run every check on the server and change nothing")
	}
	if md.Input().Fields().ByName(rpc.IgnoreManagerField) != nil && !o.Settled {
		fs.BoolVar(&b.ignoreManager, ignoreManagerFlag, false, ignoreManagerUsage)
	}
	if o.Secret {
		fs.BoolVar(&b.show, "show-secret", false, "Print the secret to stdout (the rest goes to stderr)")
		fs.StringVar(&b.secret, "secret-file", "", "Write the secret to this new file, readable only by you")
	}
	if o.List {
		in := md.Input().Fields()
		if in.ByName("filter") != nil {
			fs.StringVar(&b.filter, "filter", "", "FlyQL filter on the fields of the list")
		}
		if in.ByName("order_by") != nil {
			fs.StringVar(&b.orderBy, "order-by", "", "Sort order, such as \"name desc\"")
		}
		if in.ByName("page_size") != nil {
			fs.IntVar(&b.limit, "limit", 0, "Items per page (default: the server's page size)")
			fs.StringVar(&b.token, "page-token", "", "Continue from this page token")
			fs.BoolVar(&b.all, "all", false, "Read every page")
		}
	}
	switch {
	case rest:
		c.Args = cobra.MinimumNArgs(required)
	case total == 0:
		c.Args = cobra.NoArgs
	case o.Object != "" && o.Kind != "":
		c.Args = cobra.RangeArgs(0, total)
	default:
		c.Args = cobra.RangeArgs(required, total)
	}
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		return s.runOp(cmd, b, args)
	})
	var inputs, flags []string
	for _, f := range o.Fields {
		kinds := f.Kinds
		if len(kinds) == 0 || !strings.Contains(f.Path, kindPlaceholder) {
			kinds = []string{""}
		}
		for _, k := range kinds {
			p := o.pathFor(f, k)
			if _, secret := b.stdin[f.Flag]; secret {
				inputs = append(inputs, f.Flag+"="+p)
				continue
			}
			if !f.Arg && !f.Select {
				flags = append(flags, f.Flag+"="+p)
			}
		}
	}
	c.Annotations = map[string]string{annotationInputs: strings.Join(inputs, ","), annotationFields: strings.Join(flags, ",")}
	if o.Secret {
		c.Annotations[annotationSecret] = "true"
	}
	sample := any(rpc.New(md.Output()))
	if o.List {
		sample = output.List{}
	}
	return RPC(Output(c, sample), rpc.Name(md))
}

func (s *State) runOp(cmd *cobra.Command, b *built, args []string) (output.Result, error) {
	o, md := b.op, b.md
	if o.Secret {
		if err := s.secretFlags(cmd, b.show, b.secret); err != nil {
			return output.Result{}, err
		}
	}
	req := rpc.New(md.Input())
	m := req.ProtoReflect()
	var decoded manifest.Decoded
	var inputs []secretInput
	if b.file != "" {
		d, err := s.readManifest(b, m)
		if err != nil {
			return output.Result{}, err
		}
		decoded = d
	}
	given := map[string]bool{}
	if err := s.applyArgs(b, m, args, decoded, given); err != nil {
		return output.Result{}, err
	}
	kind, err := s.kindOf(cmd, b, m)
	if err != nil {
		return output.Result{}, err
	}
	var mask []string
	for _, p := range decoded.Paths {
		if o.Object != "" {
			p = o.Object + "." + p
		}
		mask = append(mask, p)
	}
	var cl *client.Client
	dial := func() (*client.Client, error) {
		if cl != nil {
			return cl, nil
		}
		c, _, err := s.Dial(cmd.Context())
		cl = c
		return c, err
	}
	defer func() {
		if cl != nil {
			cl.Close()
		}
	}()
	needKind := false
	for _, f := range o.Fields {
		if !f.Arg && !f.Select && strings.Contains(f.Path, kindPlaceholder) && b.changed(cmd, f) {
			needKind = true
		}
	}
	if needKind && kind == "" && o.Lookup != nil {
		c, err := dial()
		if err != nil {
			return output.Result{}, err
		}
		if kind, err = o.Lookup(cmd.Context(), c, m); err != nil {
			return output.Result{}, err
		}
	}
	for _, f := range o.Fields {
		if f.Arg || !b.changed(cmd, f) {
			continue
		}
		if len(f.Kinds) > 0 && strings.Contains(f.Path, kindPlaceholder) {
			if kind == "" {
				return output.Result{}, errs.Usage(fmt.Sprintf("--%s needs the kind; add --kind.", f.Flag))
			}
			if !slices.Contains(f.Kinds, kind) {
				return output.Result{}, errs.Usage(fmt.Sprintf("--%s is not a setting of a %s %s.", f.Flag, kind, o.resourceName()))
			}
		}
		path := o.pathFor(f, kind)
		if f.Select {
			if err := selectBranch(m, md.Input(), path, b.values[f.Flag].values); err != nil {
				return output.Result{}, errs.Usage(fmt.Sprintf("--%s: %v", f.Flag, err))
			}
			od, _ := resolveOneof(md.Input(), path)
			branch := od.Fields().ByName(protoreflect.Name(strings.ReplaceAll(lastValue(b.values[f.Flag].values), "-", "_")))
			mask = append(mask, strings.TrimSuffix(path, string(od.Name()))+string(branch.Name()))
			continue
		}
		chain, err := resolve(md.Input(), path)
		if err != nil {
			return output.Result{}, errs.Usage(err.Error())
		}
		fd := chain[len(chain)-1]
		if rpc.InputOnly(fd) {
			inputs = append(inputs, secretInput{field: f, path: path, chain: chain})
			mask = append(mask, path)
			continue
		}
		if err := setValue(mutableParent(m, chain), fd, b.values[f.Flag].values); err != nil {
			return output.Result{}, errs.Usage(fmt.Sprintf("--%s: %v", f.Flag, err))
		}
		mask = append(mask, path)
	}
	if err := s.checkStdin(b, inputs); err != nil {
		return output.Result{}, err
	}
	var unchecked []string
	for _, in := range inputs {
		if b.dryRun {
			unchecked = append(unchecked, secretName(in.path))
			continue
		}
		value, err := s.readSecretInput(cmd, b, in.field)
		if err != nil {
			return output.Result{}, err
		}
		mutableParent(m, in.chain).Set(in.chain[len(in.chain)-1], protoreflect.ValueOfString(value))
	}
	for _, p := range decoded.Secrets {
		unchecked = append(unchecked, secretName(o.Object+"."+p))
	}
	if b.dryRun {
		m.Set(md.Input().Fields().ByName("validate_only"), protoreflect.ValueOfBool(true))
		if fd := md.Input().Fields().ByName("unchecked_secrets"); fd != nil && len(unchecked) > 0 {
			list := m.Mutable(fd).List()
			for _, u := range dedupe(unchecked) {
				list.Append(protoreflect.ValueOfString(u))
			}
		}
	}
	if msg := o.missing(cmd, b, given); msg != "" {
		return output.Result{}, errs.Usage(msg)
	}
	if o.Update {
		paths := writable(md.Input(), o.Object, objectPaths(o.Object, mask))
		if len(paths) == 0 {
			return output.Result{}, errs.Usage("Nothing to change: give a flag of a field, or -f with a manifest.")
		}
		if fd := md.Input().Fields().ByName("update_mask"); fd != nil {
			fm := &fieldmaskpb.FieldMask{Paths: paths}
			m.Set(fd, protoreflect.ValueOfMessage(fm.ProtoReflect()))
		}
	}
	if o.Prepare != nil {
		if err := o.Prepare(cmd, m); err != nil {
			return output.Result{}, err
		}
	}
	question := confirmation(md, m)
	if o.Confirm != nil {
		question = o.Confirm(m)
	}
	if question != "" && !b.dryRun {
		if err := s.Confirm(question); err != nil {
			return output.Result{}, err
		}
	}
	c, err := dial()
	if err != nil {
		return output.Result{}, err
	}
	if o.List {
		return s.list(cmd, c, b, req)
	}
	resp, err := s.callManaged(cmd.Context(), b.ignoreManager, req, func() (proto.Message, error) {
		return s.callWithPrompt(cmd, c, b, req, inputs)
	})
	if err != nil {
		return output.Result{}, err
	}
	if o.Secret {
		return s.secretResult(cmd, b.show, b.secret, resp, o.View)
	}
	rpc.Redact(resp)
	return s.result(cmd, o, req, resp)
}

func (o op) resourceName() string {
	name, _, _ := strings.Cut(o.Object, "_")
	if name == "" {
		return "resource"
	}
	return name
}

func (o op) missing(cmd *cobra.Command, b *built, given map[string]bool) string {
	for _, f := range o.Fields {
		if f.Arg && !f.Optional && !given[f.Flag] {
			return fmt.Sprintf("<%s> is required.", f.Flag)
		}
		if o.Update || b.file != "" {
			continue
		}
		if f.Required && !given[f.Flag] && !b.changed(cmd, f) {
			flag := "--" + f.Flag
			if _, ok := b.stdin[f.Flag]; ok {
				flag = "--" + f.Flag + "-stdin or --" + f.Flag + "-file"
			}
			return flag + " is required."
		}
	}
	return ""
}

func (b *built) changed(cmd *cobra.Command, f field) bool {
	if on, ok := b.stdin[f.Flag]; ok {
		return *on || *b.files[f.Flag] != ""
	}
	return cmd.Flags().Changed(f.Flag)
}

func lastValue(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[len(v)-1]
}

func selectBranch(m protoreflect.Message, md protoreflect.MessageDescriptor, path string, raw []string) error {
	od, err := resolveOneof(md, path)
	if err != nil {
		return err
	}
	name := strings.ReplaceAll(strings.TrimSpace(lastValue(raw)), "-", "_")
	branch := od.Fields().ByName(protoreflect.Name(name))
	if branch == nil {
		return fmt.Errorf("%q is not one of %s", lastValue(raw), strings.Join(branchNames(od), ", "))
	}
	parent := m
	if i := strings.LastIndex(path, "."); i >= 0 {
		chain, err := resolve(md, path[:i])
		if err != nil {
			return err
		}
		parent = m
		for _, fd := range chain {
			parent = parent.Mutable(fd).Message()
		}
	}
	if parent.WhichOneof(od) != branch {
		parent.Mutable(branch)
	}
	return nil
}

func (s *State) kindOf(cmd *cobra.Command, b *built, m protoreflect.Message) (string, error) {
	o := b.op
	if o.Oneof == "" {
		return "", nil
	}
	for _, f := range o.Fields {
		if f.Select && f.Path == o.Oneof && cmd.Flags().Changed(f.Flag) {
			name := strings.ReplaceAll(lastValue(b.values[f.Flag].values), "-", "_")
			od, err := resolveOneof(b.md.Input(), o.Oneof)
			if err != nil {
				return "", err
			}
			if od.Fields().ByName(protoreflect.Name(name)) == nil {
				return "", errs.Usage(fmt.Sprintf("--%s %q is not one of %s.", f.Flag, lastValue(b.values[f.Flag].values), strings.Join(branchNames(od), ", ")))
			}
			return name, nil
		}
	}
	od, err := resolveOneof(b.md.Input(), o.Oneof)
	if err != nil {
		return "", err
	}
	parent := m
	if i := strings.LastIndex(o.Oneof, "."); i >= 0 {
		chain, err := resolve(b.md.Input(), o.Oneof[:i])
		if err != nil {
			return "", err
		}
		for _, fd := range chain {
			if !parent.Has(fd) {
				return "", nil
			}
			parent = parent.Get(fd).Message()
		}
	}
	if set := parent.WhichOneof(od); set != nil {
		return string(set.Name()), nil
	}
	return "", nil
}

func (s *State) readManifest(b *built, m protoreflect.Message) (manifest.Decoded, error) {
	o := b.op
	docs, err := manifest.Read(b.file, s.Env.In)
	if err != nil {
		return manifest.Decoded{}, errs.Usage(err.Error())
	}
	if len(docs) != 1 {
		return manifest.Decoded{}, errs.Usage(fmt.Sprintf("%s holds %d manifests; this command takes one. telescopectl apply takes many.", b.file, len(docs)))
	}
	doc := docs[0]
	if doc.Kind != o.Kind {
		if _, known := specOf(doc.Kind); known {
			return manifest.Decoded{}, errs.Usage(fmt.Sprintf("%s: kind is %s, but this command takes %s.", doc.Origin, doc.Kind, o.Kind))
		}
		return manifest.Decoded{}, errs.Usage(fmt.Sprintf("%s: the kind is not %s; this command takes %s.", doc.Origin, o.Kind, o.Kind))
	}
	objFd := m.Descriptor().Fields().ByName(protoreflect.Name(o.Object))
	obj := m.Mutable(objFd).Message().Interface()
	c, err := s.CurrentContext()
	if err != nil {
		return manifest.Decoded{}, err
	}
	refs, err := contextRefs(s, c, b.allowE, b.allowF, !b.dryRun)
	if err != nil {
		return manifest.Decoded{}, err
	}
	d, err := manifest.Decode(doc, obj, refs)
	if err != nil {
		return d, errs.Usage(err.Error())
	}
	for k, v := range d.Address {
		fd := m.Descriptor().Fields().ByName(protoreflect.Name(k))
		if fd == nil || fd.Kind() != protoreflect.StringKind || fd.IsList() {
			return d, errs.Usage(fmt.Sprintf("%s: metadata.%s is not a field of a %s manifest.", doc.Origin, k, o.Kind))
		}
		m.Set(fd, protoreflect.ValueOfString(v))
	}
	return d, nil
}

func (s *State) applyArgs(b *built, m protoreflect.Message, args []string, decoded manifest.Decoded, given map[string]bool) error {
	i := 0
	for _, f := range b.op.Fields {
		if !f.Arg {
			continue
		}
		chain, err := resolve(b.md.Input(), f.Path)
		if err != nil {
			return err
		}
		fd := chain[len(chain)-1]
		if i >= len(args) {
			parent := m
			for _, c := range chain[:len(chain)-1] {
				if !parent.Has(c) {
					parent = nil
					break
				}
				parent = parent.Get(c).Message()
			}
			if parent != nil && parent.Has(fd) {
				given[f.Flag] = true
			}
			i++
			continue
		}
		parent := mutableParent(m, chain)
		if f.Rest {
			if err := setValue(parent, fd, args[i:]); err != nil {
				return errs.Usage(fmt.Sprintf("<%s>: %v", f.Flag, err))
			}
			given[f.Flag] = true
			return nil
		}
		if parent.Has(fd) && fd.Kind() == protoreflect.StringKind && parent.Get(fd).String() != args[i] {
			return errs.Usage(fmt.Sprintf("<%s> is %q, but the manifest says %q.", f.Flag, args[i], parent.Get(fd).String()))
		}
		if err := setValue(parent, fd, []string{args[i]}); err != nil {
			return errs.Usage(fmt.Sprintf("<%s>: %v", f.Flag, err))
		}
		given[f.Flag] = true
		i++
	}
	return nil
}

func objectPaths(object string, mask []string) []string {
	var out []string
	for _, p := range dedupe(mask) {
		if object != "" {
			rest, ok := strings.CutPrefix(p, object+".")
			if !ok {
				continue
			}
			p = rest
		}
		out = append(out, p)
	}
	slices.Sort(out)
	var kept []string
	for _, p := range out {
		covered := false
		for _, q := range kept {
			if strings.HasPrefix(p, q+".") {
				covered = true
			}
		}
		if !covered {
			kept = append(kept, p)
		}
	}
	return kept
}

func dedupe(in []string) []string {
	var out []string
	for _, v := range in {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func secretName(path string) string {
	parts := strings.Split(path, ".")
	last := parts[len(parts)-1]
	if last == "content" && len(parts) > 1 {
		return parts[len(parts)-2]
	}
	return last
}

type secretInput struct {
	field field
	path  string
	chain []protoreflect.FieldDescriptor
}

func (s *State) checkStdin(b *built, inputs []secretInput) error {
	var users []string
	if b.file == "-" {
		users = append(users, "-f -")
	}
	for _, in := range inputs {
		if *b.stdin[in.field.Flag] {
			if *b.files[in.field.Flag] != "" {
				return errs.Usage(fmt.Sprintf("Use --%s-stdin or --%s-file, not both.", in.field.Flag, in.field.Flag))
			}
			users = append(users, "--"+in.field.Flag+"-stdin")
		}
	}
	if len(users) > 1 {
		return errs.Usage("Only one input can read stdin: " + strings.Join(users, ", ") + ". Read the others from files.")
	}
	return nil
}

func (s *State) readSecretInput(cmd *cobra.Command, b *built, f field) (string, error) {
	var raw []byte
	var err error
	if *b.stdin[f.Flag] {
		raw, err = io.ReadAll(s.Env.In)
	} else {
		raw, err = os.ReadFile(*b.files[f.Flag])
	}
	if err != nil {
		return "", errs.Usage(fmt.Sprintf("Cannot read %s: %v", f.Usage, err))
	}
	value := strings.TrimRight(string(raw), "\r\n")
	if value == "" {
		return "", errs.Usage(fmt.Sprintf("%s is empty.", f.Usage))
	}
	return value, nil
}

func (s *State) callWithPrompt(cmd *cobra.Command, cl *client.Client, b *built, req proto.Message, given []secretInput) (proto.Message, error) {
	resp, err := rpc.Call(cmd.Context(), cl, b.md, req)
	if err == nil {
		return resp, nil
	}
	var ce *client.Error
	if !errors.As(err, &ce) || len(ce.Fields) == 0 || b.dryRun {
		return nil, err
	}
	m := req.ProtoReflect()
	for _, f := range b.op.Fields {
		if _, secret := b.stdin[f.Flag]; !secret {
			continue
		}
		kind, _ := s.kindOf(cmd, b, m)
		path := b.op.pathFor(f, kind)
		if _, asked := ce.Fields[path]; !asked || slices.ContainsFunc(given, func(in secretInput) bool { return in.path == path }) {
			continue
		}
		hint := fmt.Sprintf("Give %s with --%s-stdin or --%s-file PATH.", f.Usage, f.Flag, f.Flag)
		if !s.Env.InTTY || s.Agent.Agent || s.Env.ReadSecret == nil {
			return nil, errs.From(err).WithHint(hint)
		}
		value, rerr := s.Env.ReadSecret(output.Sanitize(ce.Fields[path], false) + "\n" + strings.ToUpper(f.Usage[:1]) + f.Usage[1:] + ": ")
		if rerr != nil || value == "" {
			return nil, errs.From(err).WithHint(hint)
		}
		chain, rerr := resolve(b.md.Input(), path)
		if rerr != nil {
			return nil, err
		}
		mutableParent(m, chain).Set(chain[len(chain)-1], protoreflect.ValueOfString(value))
		if fd := b.md.Input().Fields().ByName("update_mask"); fd != nil && m.Has(fd) {
			fm := m.Get(fd).Message().Interface().(*fieldmaskpb.FieldMask)
			rel := objectPaths(b.op.Object, []string{path})
			fm.Paths = objectPaths("", append(fm.Paths, rel...))
		}
		return rpc.Call(cmd.Context(), cl, b.md, req)
	}
	return nil, err
}

func (s *State) result(cmd *cobra.Command, o op, req, resp proto.Message) (output.Result, error) {
	if o.Shape != nil {
		data, err := o.Shape(resp)
		return output.Result{Data: data, View: o.View}, err
	}
	if o.Kind != "" && s.manifestOutput(cmd) {
		address := map[string]string{}
		for _, k := range o.Meta {
			if resp.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(k)) != nil {
				continue
			}
			if fd := req.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(k)); fd != nil && fd.Kind() == protoreflect.StringKind {
				address[k] = req.ProtoReflect().Get(fd).String()
			}
		}
		doc, err := manifest.Encode(o.Kind, resp, o.Meta, address)
		if err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: doc, Raw: true}, nil
	}
	if resp.ProtoReflect().Descriptor().FullName() == "google.protobuf.Empty" {
		return output.Result{Data: map[string]any{"done": true}, View: &output.View{Columns: []output.Column{{Header: "Done", Path: "done"}}, Name: "done"}}, nil
	}
	return output.Result{Data: resp, View: o.View}, nil
}

func (s *State) manifestOutput(cmd *cobra.Command) bool {
	return s.printer != nil && s.printer.Opts.Format == output.FormatYAML && s.flags.jq == "" && s.flags.fields == "" && cmd.Name() == "get"
}

func (s *State) list(cmd *cobra.Command, cl *client.Client, b *built, req proto.Message) (output.Result, error) {
	m := req.ProtoReflect()
	in := b.md.Input().Fields()
	if b.filter != "" {
		m.Set(in.ByName("filter"), protoreflect.ValueOfString(b.filter))
	}
	if b.orderBy != "" {
		m.Set(in.ByName("order_by"), protoreflect.ValueOfString(b.orderBy))
	}
	if b.limit > 0 {
		m.Set(in.ByName("page_size"), protoreflect.ValueOfInt32(int32(b.limit)))
	}
	if b.token != "" {
		m.Set(in.ByName("page_token"), protoreflect.ValueOfString(b.token))
	}
	items := itemsField(b.md.Output())
	out := output.List{Items: []any{}}
	for {
		resp, err := rpc.Call(cmd.Context(), cl, b.md, req)
		if err != nil {
			return output.Result{}, err
		}
		rpc.Redact(resp)
		r := resp.ProtoReflect()
		if items != nil {
			l := r.Get(items).List()
			for i := range l.Len() {
				g, err := output.Generic(l.Get(i).Message().Interface())
				if err != nil {
					return output.Result{}, err
				}
				out.Items = append(out.Items, g)
			}
		}
		next := ""
		if fd := b.md.Output().Fields().ByName("next_page_token"); fd != nil {
			next = r.Get(fd).String()
		}
		if next == "" || !b.all {
			out.NextPageToken = next
			out.Truncated = next != ""
			break
		}
		if next == m.Get(in.ByName("page_token")).String() {
			return output.Result{}, errs.New(errs.CodeInternal, "The server returned the same page token twice.", errs.ExitError)
		}
		m.Set(in.ByName("page_token"), protoreflect.ValueOfString(next))
	}
	res := output.Result{Data: out, View: b.op.View}
	if out.NextPageToken != "" {
		argv := withoutFlags(s.Command(), "page-token")
		if b.op.Pin != nil {
			drop, add := b.op.Pin(m)
			argv = append(withoutFlags(argv, drop...), add...)
		}
		res.Next = [][]string{append(argv, "--page-token", out.NextPageToken)}
	}
	return res, nil
}

func withoutFlags(argv []string, names ...string) []string {
	var out []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		matched := false
		for _, n := range names {
			if a == "--"+n {
				matched = true
				i++
				break
			}
			if strings.HasPrefix(a, "--"+n+"=") {
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, a)
		}
	}
	return out
}

func itemsField(md protoreflect.MessageDescriptor) protoreflect.FieldDescriptor {
	for i := range md.Fields().Len() {
		fd := md.Fields().Get(i)
		if fd.IsList() && fd.Kind() == protoreflect.MessageKind {
			return fd
		}
	}
	return nil
}

func lookupKind(getMethod, slugPath, oneof string) func(ctx context.Context, cl *client.Client, req protoreflect.Message) (string, error) {
	return func(ctx context.Context, cl *client.Client, req protoreflect.Message) (string, error) {
		md := mustMethod(getMethod)
		chain, err := resolve(req.Descriptor(), slugPath)
		if err != nil {
			return "", err
		}
		v := req
		for _, fd := range chain[:len(chain)-1] {
			v = v.Get(fd).Message()
		}
		get := rpc.New(md.Input())
		get.ProtoReflect().Set(md.Input().Fields().ByName("slug"), v.Get(chain[len(chain)-1]))
		resp, err := rpc.Call(ctx, cl, md, get)
		if err != nil {
			return "", err
		}
		r := resp.ProtoReflect()
		od := r.Descriptor().Oneofs().ByName(protoreflect.Name(oneof))
		if set := r.WhichOneof(od); set != nil {
			return string(set.Name()), nil
		}
		return "", errs.New(errs.CodeInternal, "The server did not say the kind of "+v.Get(chain[len(chain)-1]).String()+".", errs.ExitError)
	}
}

func valueAt(m protoreflect.Message, path string) string {
	chain, err := resolve(m.Descriptor(), path)
	if err != nil {
		return ""
	}
	for _, fd := range chain[:len(chain)-1] {
		if !m.Has(fd) {
			return ""
		}
		m = m.Get(fd).Message()
	}
	fd := chain[len(chain)-1]
	v := m.Get(fd)
	switch {
	case fd.Kind() == protoreflect.EnumKind:
		return rpc.EnumName(fd.Enum(), v.Enum())
	case fd.Kind() == protoreflect.MessageKind && !fd.IsList():
		sub := v.Message()
		kind := sub.Descriptor().Fields().ByName("kind")
		name := sub.Descriptor().Fields().ByName("name")
		if kind != nil && name != nil {
			k := rpc.EnumName(kind.Enum(), sub.Get(kind).Enum())
			if n := sub.Get(name).String(); n != "" {
				return k + "/" + n
			}
			return k
		}
		return ""
	case fd.IsList():
		return ""
	}
	return v.String()
}

func confirmDelete(what string, paths ...string) func(protoreflect.Message) string {
	return func(m protoreflect.Message) string {
		parts := make([]string, len(paths))
		for i, p := range paths {
			parts[i] = valueAt(m, p)
		}
		return fmt.Sprintf("Delete %s %s?", what, strings.Join(parts, " "))
	}
}

func writable(in protoreflect.MessageDescriptor, object string, paths []string) []string {
	var out []string
	for _, p := range paths {
		full := p
		if object != "" {
			full = object + "." + p
		}
		chain, err := resolve(in, full)
		if err == nil && rpc.Has(chain[len(chain)-1], annotations.FieldBehavior_IMMUTABLE) {
			continue
		}
		out = append(out, p)
	}
	return out
}
