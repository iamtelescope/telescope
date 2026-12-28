package cmd

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"gopkg.in/yaml.v3"

	"github.com/iamtelescope/telescope/api/client"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/manifest"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

type kindSpec struct {
	Kind   string
	Names  []string
	Object string
	Meta   []string
	Get    string
	Create string
	Update string
	Order  int
}

var kindSpecs = []kindSpec{
	{Kind: "SystemSettings", Names: []string{"settings"}, Object: "system_settings", Get: "SystemSettingsService/GetSystemSettings", Update: "SystemSettingsService/UpdateSystemSettings", Order: 0},
	{Kind: "SystemGuardrails", Object: "system_guardrails", Get: "GuardrailService/GetSystemGuardrails", Update: "GuardrailService/UpdateSystemGuardrails", Order: 0},
	{Kind: "Role", Names: []string{"role"}, Object: "role", Meta: []string{"kind", "slug"}, Get: "RoleService/GetRole", Create: "RoleService/CreateRole", Update: "RoleService/UpdateRole", Order: 1},
	{Kind: "Group", Names: []string{"group"}, Object: "group", Meta: []string{"slug"}, Get: "GroupService/GetGroup", Create: "GroupService/CreateGroup", Update: "GroupService/UpdateGroup", Order: 1},
	{Kind: "ServiceAccount", Names: []string{"serviceaccount", "sa"}, Object: "service_account", Meta: []string{"slug"}, Get: "ServiceAccountService/GetServiceAccount", Create: "ServiceAccountService/CreateServiceAccount", Update: "ServiceAccountService/UpdateServiceAccount", Order: 1},
	{Kind: "Connection", Names: []string{"connection", "conn"}, Object: "connection", Meta: []string{"slug"}, Get: "ConnectionService/GetConnection", Create: "ConnectionService/CreateConnection", Update: "ConnectionService/UpdateConnection", Order: 2},
	{Kind: "Source", Names: []string{"source", "src"}, Object: "source", Meta: []string{"slug"}, Get: "SourceService/GetSource", Create: "SourceService/CreateSource", Update: "SourceService/UpdateSource", Order: 3},
	{Kind: "SavedView", Names: []string{"view"}, Object: "saved_view", Meta: []string{"source", "slug"}, Get: "SavedViewService/GetSavedView", Create: "SavedViewService/CreateSavedView", Update: "SavedViewService/UpdateSavedView", Order: 4},
	{Kind: "Guardrails", Names: []string{"guardrails", "gr"}, Object: "guardrails", Meta: []string{"resource"}, Get: "GuardrailService/GetGuardrails", Update: "GuardrailService/UpdateGuardrails", Order: 4},
	{Kind: "GuardrailOverride", Names: []string{"override"}, Object: "guardrail_override", Meta: []string{"resource", "subject"}, Get: "GuardrailService/GetGuardrailOverride", Create: "GuardrailService/CreateGuardrailOverride", Update: "GuardrailService/UpdateGuardrailOverride", Order: 5},
	{Kind: "SystemGuardrailOverride", Object: "system_guardrail_override", Meta: []string{"subject"}, Get: "GuardrailService/GetSystemGuardrailOverride", Create: "GuardrailService/CreateSystemGuardrailOverride", Update: "GuardrailService/UpdateSystemGuardrailOverride", Order: 5},
	{Kind: "Binding", Meta: []string{"resource", "subject", "role"}, Get: "AccessService/ListRoleBindings", Create: "AccessService/GrantRole", Order: 6},
}

func specOf(kind string) (kindSpec, bool) {
	for _, k := range kindSpecs {
		if k.Kind == kind {
			return k, true
		}
	}
	return kindSpec{}, false
}

func kindNames() []string {
	var out []string
	for _, k := range kindSpecs {
		out = append(out, k.Kind)
	}
	return out
}

func (k kindSpec) objectDescriptor() protoreflect.MessageDescriptor {
	if k.Object == "" {
		return mustMethod(k.Get).Input()
	}
	return mustMethod(k.Get).Output()
}

type target struct {
	spec    kindSpec
	doc     manifest.Document
	desired proto.Message
	decoded manifest.Decoded
	getReq  proto.Message
	current proto.Message
	address string
	refs    []string
}

func (t *target) label() string {
	return strings.TrimSpace(t.spec.Kind + " " + t.address)
}

func (s *State) loadTargets(files []string, refs manifest.Refs) ([]*target, error) {
	var docs []manifest.Document
	for _, f := range files {
		got, err := manifest.Read(f, s.Env.In)
		if err != nil {
			return nil, errs.Usage(err.Error())
		}
		docs = append(docs, got...)
	}
	if len(docs) == 0 {
		return nil, errs.Usage("No manifest to read: give -f FILE, a directory, or - for stdin.")
	}
	var out []*target
	seen := map[string]string{}
	for _, doc := range docs {
		t, err := newTarget(doc, refs)
		if err != nil {
			return nil, err
		}
		key := t.spec.Kind + " " + t.address
		if prev, dup := seen[key]; dup {
			return nil, errs.Usage(fmt.Sprintf("%s and %s both describe %s.", prev, doc.Origin, t.label()))
		}
		seen[key] = doc.Origin
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].spec.Order < out[j].spec.Order })
	return out, nil
}

func newTarget(doc manifest.Document, refs manifest.Refs) (*target, error) {
	spec, ok := specOf(doc.Kind)
	if !ok {
		return nil, errs.Usage(fmt.Sprintf("%s: the kind is not one telescopectl can apply; use one of %s.", doc.Origin, strings.Join(kindNames(), ", ")))
	}
	t := &target{spec: spec, doc: doc}
	if spec.Object == "" {
		return t, t.bindingTarget()
	}
	obj := rpc.New(spec.objectDescriptor())
	d, err := manifest.Decode(doc, obj, refs)
	if err != nil {
		var fe *manifest.FieldError
		if errors.As(err, &fe) {
			return nil, errs.Usage(err.Error())
		}
		return nil, errs.Usage(err.Error())
	}
	t.desired, t.decoded = obj, d
	getMD := mustMethod(spec.Get).Input()
	req := rpc.New(getMD).ProtoReflect()
	var parts []string
	for _, key := range spec.Meta {
		fd := getMD.Fields().ByName(protoreflect.Name(key))
		if fd == nil {
			return nil, errs.New(errs.CodeInternal, fmt.Sprintf("%s: %s has no field %s", spec.Kind, getMD.FullName(), key), errs.ExitError)
		}
		ofd := obj.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(key))
		switch {
		case ofd != nil && obj.ProtoReflect().Has(ofd):
			req.Set(fd, obj.ProtoReflect().Get(ofd))
		case d.Address[key] != "":
			if err := setValue(req, fd, []string{d.Address[key]}); err != nil {
				return nil, errs.Usage(fmt.Sprintf("%s: metadata.%s: %v", doc.Origin, key, err))
			}
		default:
			return nil, errs.Usage(fmt.Sprintf("%s: metadata.%s is required for a %s.", doc.Origin, key, spec.Kind))
		}
		parts = append(parts, addressText(req, fd))
	}
	t.getReq = req.Interface()
	t.address = strings.Join(parts, "/")
	t.refs = dependencies(spec, obj, d)
	return t, nil
}

func (t *target) bindingTarget() error {
	if len(t.doc.Spec) > 0 {
		return errs.Usage(fmt.Sprintf("%s: a Binding has no spec; it is metadata.resource, metadata.subject and metadata.role.", t.doc.Origin))
	}
	req := rpc.New(mustMethod(t.spec.Create).Input()).ProtoReflect()
	var parts []string
	for _, key := range t.spec.Meta {
		raw, _ := t.doc.Metadata[key].(string)
		if raw == "" {
			return errs.Usage(fmt.Sprintf("%s: metadata.%s is required for a Binding.", t.doc.Origin, key))
		}
		fd := req.Descriptor().Fields().ByName(protoreflect.Name(key))
		if err := setValue(req, fd, []string{raw}); err != nil {
			return errs.Usage(fmt.Sprintf("%s: metadata.%s: %v", t.doc.Origin, key, err))
		}
		parts = append(parts, addressText(req, fd))
	}
	for k := range t.doc.Metadata {
		if !slices.Contains(t.spec.Meta, k) {
			return errs.Usage(fmt.Sprintf("%s: metadata.%s: unknown field; a Binding has resource, subject and role.", t.doc.Origin, k))
		}
	}
	t.desired = req.Interface()
	t.address = strings.Join(parts, "/")
	m := req
	t.refs = []string{resourceRef(m.Get(m.Descriptor().Fields().ByName("resource")).Message()), subjectRef(m.Get(m.Descriptor().Fields().ByName("subject")).Message())}
	return nil
}

func addressText(m protoreflect.Message, fd protoreflect.FieldDescriptor) string {
	v := m.Get(fd)
	switch fd.Kind() {
	case protoreflect.EnumKind:
		return rpc.EnumName(fd.Enum(), v.Enum())
	case protoreflect.MessageKind:
		msg := v.Message()
		kind := msg.Descriptor().Fields().ByName("kind")
		name := msg.Descriptor().Fields().ByName("name")
		if kind == nil || name == nil {
			return ""
		}
		k := rpc.EnumName(kind.Enum(), msg.Get(kind).Enum())
		if n := msg.Get(name).String(); n != "" {
			return k + "/" + n
		}
		return k
	}
	return v.String()
}

func resourceRef(m protoreflect.Message) string {
	k := m.Descriptor().Fields().ByName("kind")
	n := m.Descriptor().Fields().ByName("name")
	if k == nil || n == nil {
		return ""
	}
	switch rpc.EnumName(k.Enum(), m.Get(k).Enum()) {
	case "source":
		return "Source " + m.Get(n).String()
	case "connection":
		return "Connection " + m.Get(n).String()
	case "service-account":
		return "ServiceAccount " + m.Get(n).String()
	}
	return ""
}

func subjectRef(m protoreflect.Message) string {
	k := m.Descriptor().Fields().ByName("kind")
	n := m.Descriptor().Fields().ByName("name")
	if k == nil || n == nil {
		return ""
	}
	switch rpc.EnumName(k.Enum(), m.Get(k).Enum()) {
	case "group":
		return "Group " + m.Get(n).String()
	case "service-account":
		return "ServiceAccount " + m.Get(n).String()
	}
	return ""
}

func dependencies(spec kindSpec, obj proto.Message, d manifest.Decoded) []string {
	m := obj.ProtoReflect()
	fields := m.Descriptor().Fields()
	var out []string
	switch spec.Kind {
	case "Source":
		out = append(out, "Connection "+m.Get(fields.ByName("connection")).String())
	case "SavedView":
		out = append(out, "Source "+d.Address["source"])
	}
	for _, name := range []protoreflect.Name{"resource", "subject"} {
		if fd := fields.ByName(name); fd != nil && m.Has(fd) {
			if name == "resource" {
				out = append(out, resourceRef(m.Get(fd).Message()))
			} else {
				out = append(out, subjectRef(m.Get(fd).Message()))
			}
		}
	}
	return out
}

func (s *State) fetch(ctx context.Context, cl *client.Client, t *target) error {
	if t.spec.Object == "" {
		return s.fetchBinding(ctx, cl, t)
	}
	resp, err := rpc.Call(ctx, cl, mustMethod(t.spec.Get), t.getReq)
	if err != nil {
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code == codes.NotFound && t.spec.Create != "" {
			t.current = nil
			return nil
		}
		return err
	}
	t.current = resp
	return nil
}

func (s *State) fetchBinding(ctx context.Context, cl *client.Client, t *target) error {
	md := mustMethod(t.spec.Get)
	req := rpc.New(md.Input()).ProtoReflect()
	b := t.desired.ProtoReflect()
	for _, name := range []protoreflect.Name{"resource", "subject"} {
		req.Set(req.Descriptor().Fields().ByName(name), b.Get(b.Descriptor().Fields().ByName(name)))
	}
	role := b.Get(b.Descriptor().Fields().ByName("role")).String()
	req.Set(req.Descriptor().Fields().ByName("filter"), protoreflect.ValueOfString(fmt.Sprintf("role = %q", role)))
	resp, err := rpc.Call(ctx, cl, md, req.Interface())
	if err != nil {
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code == codes.NotFound {
			t.current = nil
			return nil
		}
		return err
	}
	items := resp.ProtoReflect().Get(itemsField(resp.ProtoReflect().Descriptor()))
	t.current = nil
	if items.List().Len() > 0 {
		t.current = t.desired
	}
	return nil
}

type change struct {
	Create  bool
	Lines   []string
	Reset   []string
	Secrets []string
	Note    string
}

func (c change) empty() bool {
	return !c.Create && len(c.Lines) == 0 && len(c.Reset) == 0
}

func (t *target) specMap(m proto.Message) (map[string]any, error) {
	if m == nil {
		return map[string]any{}, nil
	}
	doc, err := manifest.Encode(t.spec.Kind, m, t.spec.Meta, nil)
	if err != nil {
		return nil, err
	}
	return doc.Spec, nil
}

func (t *target) compare() (change, error) {
	var c change
	for _, p := range t.decoded.Secrets {
		c.Secrets = append(c.Secrets, p+" ← "+refText(t.doc.Spec, p)+destination(t, p))
	}
	for _, p := range t.decoded.Cleared {
		c.Secrets = append(c.Secrets, p+" ← cleared")
	}
	if t.current == nil {
		c.Create = true
		return c, nil
	}
	if t.spec.Object == "" {
		return c, nil
	}
	have, err := t.specMap(t.current)
	if err != nil {
		return c, err
	}
	want, err := t.specMap(t.desired)
	if err != nil {
		return c, err
	}
	if reflect.DeepEqual(normalize(have), normalize(want)) {
		return c, nil
	}
	c.Lines = lineDiff(yamlLines(have), yamlLines(want))
	for _, p := range flatPaths(have, "") {
		if !hasPath(want, p) {
			c.Reset = append(c.Reset, p)
		}
	}
	return c, nil
}

func (s *State) compareOnServer(ctx context.Context, cl *client.Client, t *target, created map[string]bool) (change, error) {
	c, err := t.compare()
	if err != nil || c.Create || c.empty() || !mayEdit(t.current) {
		return c, err
	}
	md := mustMethod(t.spec.Update)
	if md.Input().Fields().ByName("validate_only") == nil {
		return c, nil
	}
	for _, ref := range t.refs {
		if created[ref] {
			c.Note = "compared as the file is written: " + ref + " does not exist yet, apply makes it first"
			return c, nil
		}
	}
	req := s.writeRequest(md, t, applyOpts{dryRun: true}, true)
	ignoreManager(req)
	next, err := rpc.Call(ctx, cl, md, req)
	if ctx.Err() != nil {
		return c, ctx.Err()
	}
	if err != nil {
		c.Note = "compared as the file is written, so defaults of the server can be shown as differences; the dry run on the server failed: " + failureNote(errs.From(err))
		return c, nil
	}
	have, err := t.specMap(t.current)
	if err != nil {
		return c, err
	}
	want, err := t.specMap(next)
	if err != nil {
		return c, err
	}
	reset := c.Reset
	c.Lines, c.Reset = nil, nil
	if reflect.DeepEqual(normalize(have), normalize(want)) {
		return c, nil
	}
	c.Lines = lineDiff(yamlLines(have), yamlLines(want))
	for _, p := range reset {
		if !reflect.DeepEqual(normalize(valueIn(have, p)), normalize(valueIn(want, p))) {
			c.Reset = append(c.Reset, p)
		}
	}
	return c, nil
}

func mayEdit(m proto.Message) bool {
	fd := m.ProtoReflect().Descriptor().Fields().ByName("permissions")
	if fd == nil || !rpc.OutputOnly(fd) {
		return true
	}
	list := m.ProtoReflect().Get(fd).List()
	for i := range list.Len() {
		if list.Get(i).String() == "edit" {
			return true
		}
	}
	return false
}

func normalize(v any) any {
	raw, err := yaml.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	_ = yaml.Unmarshal(raw, &out)
	return out
}

func yamlLines(v map[string]any) []string {
	raw, err := yaml.Marshal(normalize(v))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
}

func flatPaths(m map[string]any, prefix string) []string {
	var out []string
	for k, v := range m {
		if sub, ok := v.(map[string]any); ok && len(sub) > 0 {
			out = append(out, flatPaths(sub, prefix+k+".")...)
			continue
		}
		out = append(out, prefix+k)
	}
	sort.Strings(out)
	return out
}

func hasPath(m map[string]any, path string) bool {
	return valueIn(m, path) != nil
}

func valueIn(m map[string]any, path string) any {
	cur := any(m)
	for _, part := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[part]
	}
	return cur
}

func refText(spec map[string]any, path string) string {
	cur := any(spec)
	for _, part := range strings.Split(path, ".") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return "?"
		}
		cur = mm[part]
	}
	ref, ok := cur.(map[string]any)
	if !ok {
		return "?"
	}
	for _, k := range []string{"env", "file"} {
		if v, ok := ref[k]; ok {
			return fmt.Sprintf("{%s: %v}", k, v)
		}
	}
	return "?"
}

func destination(t *target, secretPath string) string {
	if t.spec.Kind != "Connection" {
		return ""
	}
	branch, _, _ := strings.Cut(secretPath, ".")
	where := func(m proto.Message) string {
		if m == nil {
			return ""
		}
		for _, f := range []string{"host", "api_server", "address"} {
			if v := valueAt(m.ProtoReflect(), branch+"."+f); v != "" {
				if port := valueAt(m.ProtoReflect(), branch+".port"); port != "" && port != "0" {
					return v + ":" + port
				}
				return v
			}
		}
		return ""
	}
	to := where(t.desired)
	if to == "" {
		return ""
	}
	if from := where(t.current); t.current != nil && from != to {
		return " → " + to + " (a new destination; it was " + from + ")"
	}
	return " → " + to
}

const maxDiffCells = 4_000_000

func lineDiff(a, b []string) []string {
	n, m := len(a), len(b)
	if n > 0 && m > maxDiffCells/n {
		out := make([]string, 0, n+m)
		for _, line := range a {
			out = append(out, "- "+line)
		}
		for _, line := range b {
			out = append(out, "+ "+line)
		}
		return out
	}
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && a[i] == b[j]:
			out = append(out, "  "+a[i])
			i++
			j++
		case i < n && (j == m || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, "- "+a[i])
			i++
		default:
			out = append(out, "+ "+b[j])
			j++
		}
	}
	return out
}

func fullMask(md protoreflect.MessageDescriptor, msg protoreflect.Message, d manifest.Decoded, meta []string, prefix string) []string {
	var out []string
	fields := md.Fields()
	given := append(slices.Clone(d.Secrets), d.Cleared...)
	for i := range fields.Len() {
		fd := fields.Get(i)
		name := string(fd.Name())
		path := prefix + name
		if prefix == "" && slices.Contains(meta, name) {
			continue
		}
		if rpc.OutputOnly(fd) || fd.Name() == "etag" || fd.Name() == rpc.ManagerField || rpc.Has(fd, annotations.FieldBehavior_IMMUTABLE) || rpc.OutputSecret(fd) {
			continue
		}
		if od := fd.ContainingOneof(); od != nil && !od.IsSynthetic() {
			if msg == nil || msg.WhichOneof(od) != fd {
				continue
			}
		}
		if rpc.InputOnly(fd) {
			if slices.Contains(given, path) {
				out = append(out, path)
			}
			continue
		}
		if fd.Kind() == protoreflect.MessageKind && !fd.IsList() && !fd.IsMap() && len(rpc.Paths(fd.Message(), rpc.InputOnly)) > 0 {
			var sub protoreflect.Message
			if msg != nil && msg.Has(fd) {
				sub = msg.Get(fd).Message()
			}
			out = append(out, fullMask(fd.Message(), sub, d, nil, path+".")...)
			continue
		}
		out = append(out, path)
	}
	return out
}

type applyOpts struct {
	dryRun        bool
	force         bool
	ignoreManager bool
	created       map[string]bool
}

type outcome struct {
	status string
	note   string
}

func (s *State) write(ctx context.Context, cl *client.Client, t *target, o applyOpts) (outcome, error) {
	if t.current == nil {
		for _, ref := range t.refs {
			if o.dryRun && o.created[ref] {
				return outcome{status: "applied", note: "checked in part: " + ref + " is made by this apply"}, nil
			}
		}
		md := mustMethod(t.spec.Create)
		if o.dryRun && md.Input().Fields().ByName("validate_only") == nil {
			return outcome{status: "applied", note: "not checked: the server has no dry run for it"}, nil
		}
		req := s.writeRequest(md, t, o, false)
		if _, err := rpc.Call(ctx, cl, md, req); err != nil {
			return outcome{}, err
		}
		if o.dryRun {
			return outcome{status: "applied", note: "checked; would be created"}, nil
		}
		return outcome{status: "applied", note: "created"}, nil
	}
	for _, ref := range t.refs {
		if o.dryRun && o.created[ref] {
			return outcome{status: "applied", note: "checked in part: " + ref + " is made by this apply"}, nil
		}
	}
	md := mustMethod(t.spec.Update)
	if o.dryRun && md.Input().Fields().ByName("validate_only") == nil {
		return outcome{status: "applied", note: "not checked: the server has no dry run for it"}, nil
	}
	req := s.writeRequest(md, t, o, true)
	resp, err := s.callManaged(ctx, o.ignoreManager, req, func() (proto.Message, error) {
		return rpc.Call(ctx, cl, md, req)
	})
	if err != nil {
		var ce *client.Error
		if errors.As(err, &ce) && ce.Code == codes.Aborted {
			return outcome{}, errs.New("aborted", fmt.Sprintf("%s changed after it was read; nothing was written. Run the command again.", t.label()), errs.ExitError)
		}
		return outcome{}, err
	}
	if o.dryRun {
		return outcome{status: "applied", note: "checked; would be updated"}, nil
	}
	if etagOf(resp) != "" && etagOf(resp) == etagOf(t.current) {
		return outcome{status: "unchanged"}, nil
	}
	return outcome{status: "applied", note: "updated"}, nil
}

func etagOf(m proto.Message) string {
	if m == nil {
		return ""
	}
	fd := m.ProtoReflect().Descriptor().Fields().ByName("etag")
	if fd == nil {
		return ""
	}
	return m.ProtoReflect().Get(fd).String()
}

func (s *State) writeRequest(md protoreflect.MethodDescriptor, t *target, o applyOpts, update bool) proto.Message {
	req := rpc.New(md.Input()).ProtoReflect()
	fields := req.Descriptor().Fields()
	if t.spec.Object == "" {
		return t.desired
	}
	obj := proto.Clone(t.desired).ProtoReflect()
	if update && !o.force {
		if fd := obj.Descriptor().Fields().ByName("etag"); fd != nil {
			obj.Set(fd, protoreflect.ValueOfString(etagOf(t.current)))
		}
	}
	req.Set(fields.ByName(protoreflect.Name(t.spec.Object)), protoreflect.ValueOfMessage(obj))
	for k, v := range t.decoded.Address {
		if fd := fields.ByName(protoreflect.Name(k)); fd != nil {
			_ = setValue(req, fd, []string{v})
		}
	}
	if update {
		if fd := fields.ByName("update_mask"); fd != nil {
			paths := fullMask(obj.Descriptor(), obj, t.decoded, t.spec.Meta, "")
			req.Set(fd, protoreflect.ValueOfMessage((&fieldmaskpb.FieldMask{Paths: paths}).ProtoReflect()))
		}
	}
	if o.dryRun {
		if fd := fields.ByName("validate_only"); fd != nil {
			req.Set(fd, protoreflect.ValueOfBool(true))
		}
		if fd := fields.ByName("unchecked_secrets"); fd != nil {
			list := req.Mutable(fd).List()
			for _, p := range t.decoded.Secrets {
				list.Append(protoreflect.ValueOfString(secretName(p)))
			}
		}
	}
	return req.Interface()
}
