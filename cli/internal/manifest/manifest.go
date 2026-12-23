package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"gopkg.in/yaml.v3"

	"github.com/iamtelescope/telescope/cli/internal/localfs"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

const APIVersion = "telescope/v1"

const EnvPrefix = "TELESCOPE_SECRET_"

const (
	MaxFileBytes   = 8 << 20
	MaxTotalBytes  = 32 << 20
	MaxDocuments   = 10000
	maxSecretBytes = 1 << 20
)

type Document struct {
	APIVersion string         `yaml:"apiVersion" json:"apiVersion"`
	Kind       string         `yaml:"kind" json:"kind"`
	Metadata   map[string]any `yaml:"metadata" json:"metadata"`
	Spec       map[string]any `yaml:"spec" json:"spec"`

	Origin string `yaml:"-" json:"-"`
	Dir    string `yaml:"-" json:"-"`
}

func Read(path string, stdin io.Reader) ([]Document, error) {
	if path == "-" {
		raw, err := io.ReadAll(io.LimitReader(stdin, MaxFileBytes+1))
		if err != nil {
			return nil, err
		}
		if len(raw) > MaxFileBytes {
			return nil, fmt.Errorf("stdin holds more than %d bytes", MaxFileBytes)
		}
		dir, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		return Parse(raw, "stdin", dir)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	rel, err := below(cwd, path)
	if err != nil {
		return nil, err
	}
	t, err := localfs.OpenDir(cwd)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	info, err := t.Entry(rel)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		raw, _, err := t.Read(rel, MaxFileBytes)
		if err != nil {
			return nil, err
		}
		return Parse(raw, path, filepath.Dir(path))
	}
	entries, err := t.ReadDir(rel)
	if err != nil {
		return nil, err
	}
	var out []Document
	total := 0
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if e.IsDir() || ext != ".yaml" && ext != ".yml" && ext != ".json" {
			continue
		}
		raw, ok, err := t.Read(filepath.Join(rel, e.Name()), MaxFileBytes)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		total += len(raw)
		if total > MaxTotalBytes {
			return nil, fmt.Errorf("%s holds more than %d bytes of manifests", path, MaxTotalBytes)
		}
		docs, err := Parse(raw, filepath.Join(path, e.Name()), path)
		if err != nil {
			return nil, err
		}
		out = append(out, docs...)
		if len(out) > MaxDocuments {
			return nil, fmt.Errorf("%s holds more than %d documents", path, MaxDocuments)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no .yaml, .yml or .json file", path)
	}
	return out, nil
}

func ReadFile(path string, max int64) ([]byte, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	rel, err := below(cwd, path)
	if err != nil {
		return nil, err
	}
	t, err := localfs.OpenDir(cwd)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	if _, err := t.Entry(rel); err != nil {
		return nil, err
	}
	raw, ok, err := t.Read(rel, max)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s: %w", path, fs.ErrNotExist)
	}
	return raw, nil
}

func below(cwd, path string) (string, error) {
	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, abs)
	}
	abs = filepath.Clean(abs)
	bases := []string{cwd}
	if real, err := filepath.EvalSymlinks(cwd); err == nil && real != cwd {
		bases = append(bases, real)
	}
	for _, b := range bases {
		if rel, err := filepath.Rel(b, abs); err == nil && filepath.IsLocal(rel) {
			return rel, nil
		}
		if abs == b {
			return ".", nil
		}
	}
	return "", fmt.Errorf("%s is outside the working directory; run telescopectl from a directory that holds it, or give the manifest on stdin with -f -", path)
}

var topFields = []string{"apiVersion", "kind", "metadata", "spec"}

var yamlLine = regexp.MustCompile(`line (\d+)`)

func syntaxError(where string, err error) error {
	text := err.Error()
	var te *yaml.TypeError
	if !errors.As(err, &te) && !strings.ContainsAny(text, "`\"'") {
		return fmt.Errorf("%s: %s", where, strings.TrimPrefix(text, "yaml: "))
	}
	if m := yamlLine.FindStringSubmatch(text); m != nil {
		if strings.Contains(text, "already defined") {
			return fmt.Errorf("%s: line %s: a key is already defined in the same mapping", where, m[1])
		}
		return fmt.Errorf("%s: line %s is not valid YAML or JSON", where, m[1])
	}
	return fmt.Errorf("%s is not valid YAML or JSON", where)
}

func Parse(raw []byte, origin, dir string) ([]Document, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var out []Document
	for i := 1; ; i++ {
		var node yaml.Node
		err := dec.Decode(&node)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, syntaxError(origin, err)
		}
		if len(node.Content) == 0 || node.Content[0].Tag == "!!null" {
			continue
		}
		if len(out) >= MaxDocuments {
			return nil, fmt.Errorf("%s holds more than %d documents", origin, MaxDocuments)
		}
		where := origin
		if i > 1 || len(out) > 0 {
			where = fmt.Sprintf("%s (document %d)", origin, i)
		}
		root := node.Content[0]
		if root.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s: line %d: a manifest is a mapping of apiVersion, kind, metadata and spec", where, root.Line)
		}
		for j := 0; j+1 < len(root.Content); j += 2 {
			key := root.Content[j]
			if !slices.Contains(topFields, key.Value) {
				return nil, fmt.Errorf("%s: line %d: unknown top-level field; a manifest has apiVersion, kind, metadata and spec", where, key.Line)
			}
		}
		var top map[string]any
		if err := node.Decode(&top); err != nil {
			return nil, syntaxError(where, err)
		}
		doc := Document{Origin: where, Dir: dir}
		for k, v := range top {
			switch k {
			case "apiVersion":
				doc.APIVersion, _ = v.(string)
			case "kind":
				doc.Kind, _ = v.(string)
			case "metadata":
				m, ok := v.(map[string]any)
				if !ok && v != nil {
					return nil, fmt.Errorf("%s: metadata must be a mapping", where)
				}
				doc.Metadata = m
			case "spec":
				m, ok := v.(map[string]any)
				if !ok && v != nil {
					return nil, fmt.Errorf("%s: spec must be a mapping", where)
				}
				doc.Spec = m
			}
		}
		if doc.APIVersion != APIVersion {
			return nil, fmt.Errorf("%s: apiVersion must be %s", where, APIVersion)
		}
		if doc.Kind == "" {
			return nil, fmt.Errorf("%s: kind is missing", where)
		}
		out = append(out, doc)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s holds no manifest", origin)
	}
	return out, nil
}

type Refs struct {
	Getenv    func(string) string
	AllowEnv  []string
	AllowDirs []string
	Read      bool
}

type Decoded struct {
	Address map[string]string
	Paths   []string
	Secrets []string
	Cleared []string
}

type FieldError struct {
	Origin string
	Path   string
	Reason string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("%s: %s: %s", e.Origin, e.Path, e.Reason)
}

func Decode(doc Document, m proto.Message, refs Refs) (Decoded, error) {
	out := Decoded{Address: map[string]string{}}
	md := m.ProtoReflect().Descriptor()
	body := map[string]any{}
	for k, v := range doc.Spec {
		body[k] = v
	}
	keys := make([]string, 0, len(doc.Metadata))
	for k := range doc.Metadata {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := doc.Metadata[k]
		if md.Fields().ByName(protoreflect.Name(k)) != nil {
			if _, dup := body[k]; dup {
				return out, &FieldError{doc.Origin, k, "is in metadata and in spec; keep it in metadata"}
			}
			body[k] = v
			continue
		}
		s, ok := v.(string)
		if !ok {
			return out, &FieldError{doc.Origin, "metadata." + k, "must be a string"}
		}
		out.Address[k] = s
	}
	d := decoder{doc: doc, refs: refs, out: &out}
	clean, err := d.message(md, body, "")
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return out, err
	}
	if err := (protojson.UnmarshalOptions{}).Unmarshal(raw, m); err != nil {
		return out, fmt.Errorf("%s: %v", doc.Origin, err)
	}
	sort.Strings(out.Paths)
	return out, nil
}

type decoder struct {
	doc  Document
	refs Refs
	out  *Decoded
}

func (d decoder) fail(path, reason string) error {
	return &FieldError{d.doc.Origin, path, reason}
}

func descend(fd protoreflect.FieldDescriptor) bool {
	return fd.Kind() == protoreflect.MessageKind && !fd.IsList() && !fd.IsMap() &&
		!strings.HasPrefix(string(fd.Message().FullName()), "google.protobuf.")
}

func (d decoder) message(md protoreflect.MessageDescriptor, body map[string]any, prefix string) (map[string]any, error) {
	clean := map[string]any{}
	keys := make([]string, 0, len(body))
	for k := range body {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := body[k]
		path := prefix + k
		fd := md.Fields().ByName(protoreflect.Name(k))
		if fd == nil {
			return nil, d.fail(path, "unknown field; a newer telescopectl may know it")
		}
		if rpc.OutputOnly(fd) || fd.Name() == "etag" {
			return nil, d.fail(path, "is set by the server and is not part of a manifest")
		}
		if fd.Name() == rpc.ManagerField {
			return nil, d.fail(path, "is set by the tool that manages the object and is not part of a manifest")
		}
		if rpc.InputOnly(fd) {
			value, err := d.secret(path, v)
			if err != nil {
				return nil, err
			}
			if value != nil {
				clean[k] = *value
			}
			d.out.Paths = append(d.out.Paths, path)
			continue
		}
		if v == nil {
			d.out.Paths = append(d.out.Paths, path)
			continue
		}
		if descend(fd) {
			sub, ok := v.(map[string]any)
			if !ok {
				return nil, d.fail(path, "must be a mapping")
			}
			before := len(d.out.Paths)
			inner, err := d.message(fd.Message(), sub, path+".")
			if err != nil {
				return nil, err
			}
			if len(d.out.Paths) == before {
				d.out.Paths = append(d.out.Paths, path)
			}
			clean[k] = inner
			continue
		}
		if fd.Kind() == protoreflect.MessageKind && fd.IsList() && !strings.HasPrefix(string(fd.Message().FullName()), "google.protobuf.") {
			items, ok := v.([]any)
			if !ok {
				return nil, d.fail(path, "must be a list")
			}
			list := make([]any, len(items))
			for i, item := range items {
				sub, ok := item.(map[string]any)
				if !ok {
					return nil, d.fail(fmt.Sprintf("%s[%d]", path, i), "must be a mapping")
				}
				inner, err := d.sub(fd.Message(), sub, fmt.Sprintf("%s[%d].", path, i))
				if err != nil {
					return nil, err
				}
				list[i] = inner
			}
			clean[k] = list
			d.out.Paths = append(d.out.Paths, path)
			continue
		}
		clean[k] = v
		d.out.Paths = append(d.out.Paths, path)
	}
	return clean, nil
}

func (d decoder) sub(md protoreflect.MessageDescriptor, body map[string]any, prefix string) (map[string]any, error) {
	inner := decoder{doc: d.doc, refs: d.refs, out: &Decoded{Address: map[string]string{}}}
	clean, err := inner.message(md, body, prefix)
	if err != nil {
		return nil, err
	}
	d.out.Secrets = append(d.out.Secrets, inner.out.Secrets...)
	d.out.Cleared = append(d.out.Cleared, inner.out.Cleared...)
	return clean, nil
}

func (d decoder) secret(path string, v any) (*string, error) {
	ref, ok := v.(map[string]any)
	if !ok || len(ref) != 1 {
		return nil, d.fail(path, "a secret is written as a reference, not a value: {env: "+EnvPrefix+"NAME}, {file: ./name.key} or {clear: true}")
	}
	if c, ok := ref["clear"]; ok {
		if c != true {
			return nil, d.fail(path, "clear takes true")
		}
		empty := ""
		d.out.Cleared = append(d.out.Cleared, path)
		return &empty, nil
	}
	name, isEnv := ref["env"].(string)
	file, isFile := ref["file"].(string)
	if !isEnv && !isFile {
		return nil, d.fail(path, "a secret reference is {env: NAME}, {file: PATH} or {clear: true}")
	}
	d.out.Secrets = append(d.out.Secrets, path)
	if isEnv {
		if !d.envAllowed(name) {
			return nil, d.fail(path, fmt.Sprintf("the variable %s is not allowed; use a name that starts with %s, or allow it with --allow-env", name, EnvPrefix))
		}
		if !d.refs.Read {
			return nil, nil
		}
		value := d.refs.Getenv(name)
		if value == "" {
			return nil, d.fail(path, "the variable "+name+" is not set or empty")
		}
		return &value, nil
	}
	root, rel, err := d.fileAllowed(file)
	if err != nil {
		return nil, d.fail(path, err.Error())
	}
	if !d.refs.Read {
		return nil, nil
	}
	raw, err := readSecret(root, rel)
	if err != nil {
		return nil, d.fail(path, err.Error())
	}
	value := strings.TrimRight(string(raw), "\r\n")
	if value == "" {
		return nil, d.fail(path, "the file "+file+" is empty")
	}
	return &value, nil
}

func (d decoder) envAllowed(name string) bool {
	if strings.HasPrefix(name, EnvPrefix) && len(name) > len(EnvPrefix) {
		return true
	}
	for _, pattern := range d.refs.AllowEnv {
		if ok, _ := filepath.Match(pattern, name); ok {
			return true
		}
	}
	return false
}

func (d decoder) fileAllowed(file string) (string, string, error) {
	if file == "" {
		return "", "", errors.New("the file reference is empty")
	}
	var roots []string
	for _, r := range append([]string{d.doc.Dir}, d.refs.AllowDirs...) {
		if real, err := filepath.EvalSymlinks(r); err == nil {
			if abs, err := filepath.Abs(real); err == nil {
				roots = append(roots, abs)
			}
		}
	}
	candidate := file
	if !filepath.IsAbs(candidate) {
		if slices.Contains(strings.Split(filepath.ToSlash(file), "/"), "..") {
			return "", "", fmt.Errorf("the file %s leaves the directory of the manifest; allow its directory with --allow-file", file)
		}
		candidate = filepath.Join(d.doc.Dir, file)
	}
	real, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", "", fmt.Errorf("cannot read the file %s: %v", file, err)
	}
	abs, err := filepath.Abs(real)
	if err != nil {
		return "", "", err
	}
	for i, root := range roots {
		if i == 0 && filepath.IsAbs(file) {
			continue
		}
		if strings.HasPrefix(abs, root+string(filepath.Separator)) {
			rel, err := filepath.Rel(root, abs)
			if err != nil {
				return "", "", err
			}
			return root, rel, nil
		}
	}
	return "", "", fmt.Errorf("the file %s is outside the directory of the manifest (symlinks are followed); allow its directory with --allow-file", file)
}

func readSecret(root, rel string) ([]byte, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	if st, err := r.Stat(rel); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSecretBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSecretBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", rel, maxSecretBytes)
	}
	return raw, nil
}

var protoJSON = protojson.MarshalOptions{UseProtoNames: true}

func Encode(kind string, m proto.Message, metadata []string, address map[string]string) (Document, error) {
	c := proto.Clone(m)
	strip(c.ProtoReflect())
	raw, err := protoJSON.Marshal(c)
	if err != nil {
		return Document{}, err
	}
	spec := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&spec); err != nil {
		return Document{}, err
	}
	meta := map[string]any{}
	for k, v := range address {
		meta[k] = v
	}
	for _, k := range metadata {
		if v, ok := spec[k]; ok {
			meta[k] = v
			delete(spec, k)
		}
	}
	return Document{APIVersion: APIVersion, Kind: kind, Metadata: meta, Spec: spec}, nil
}

func strip(m protoreflect.Message) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if rpc.OutputOnly(fd) || rpc.InputOnly(fd) || rpc.OutputSecret(fd) || fd.Name() == "etag" || fd.Name() == rpc.ManagerField {
			m.Clear(fd)
			return true
		}
		if fd.Kind() != protoreflect.MessageKind || fd.IsMap() || strings.HasPrefix(string(fd.Message().FullName()), "google.protobuf.") {
			return true
		}
		if fd.IsList() {
			l := v.List()
			for i := range l.Len() {
				strip(l.Get(i).Message())
			}
			return true
		}
		strip(v.Message())
		return true
	})
}
