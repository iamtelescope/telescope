package filtering

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	"github.com/iamtelescope/flyql/golang/v2/flyqltype"
	pggen "github.com/iamtelescope/flyql/golang/v2/generators/postgresql"
	"github.com/iamtelescope/flyql/golang/v2/literal"

	"github.com/iamtelescope/telescope/internal/domain/listing"
)

const MaxLength = 2048

type Field struct {
	Name     string
	Column   string
	Type     string
	Values   map[string]string
	Nullable bool
}

func (f Field) FlyQLType() flyqltype.Type {
	return pggen.NormalizePostgreSQLType(f.Type)
}

func (f Field) Scalar() bool {
	switch f.FlyQLType() {
	case flyqltype.JSON, flyqltype.JSONString, flyqltype.Map, flyqltype.Array, flyqltype.Struct:
		return false
	}
	return true
}

func (f Field) EnumValues() []string {
	out := make([]string, 0, len(f.Values))
	for v := range f.Values {
		out = append(out, v)
	}
	slices.Sort(out)
	return out
}

func (f Field) identifier() string {
	id := f.Name
	if f.Column != "" {
		id = f.Column
	}
	if !f.Nullable {
		return id
	}
	switch f.FlyQLType() {
	case flyqltype.String:
		return "coalesce(" + id + ", '')"
	case flyqltype.Int, flyqltype.Float:
		return "coalesce(" + id + ", 0)"
	case flyqltype.Bool:
		return "coalesce(" + id + ", false)"
	}
	return id
}

func Enum(prefix string, values ...string) map[string]string {
	out := make(map[string]string, len(values))
	for _, v := range values {
		out[prefix+strings.ToUpper(v)] = v
	}
	return out
}

type Set struct {
	fields []Field
	byName map[string]Field
}

func NewSet(fields ...Field) *Set {
	s := &Set{fields: fields, byName: make(map[string]Field, len(fields))}
	for _, f := range fields {
		switch {
		case f.Name == "":
			panic("filtering: a field without a name")
		case f.FlyQLType() == flyqltype.Unknown:
			panic(fmt.Sprintf("filtering: field %s has an unknown type %q", f.Name, f.Type))
		case f.Values != nil && f.FlyQLType() != flyqltype.String:
			panic(fmt.Sprintf("filtering: enum field %s must be text", f.Name))
		}
		if _, dup := s.byName[f.Name]; dup {
			panic("filtering: field " + f.Name + " is defined twice")
		}
		s.byName[f.Name] = f
	}
	for _, f := range fields {
		for prefix := range s.byName {
			if strings.HasPrefix(f.Name, prefix+".") {
				panic("filtering: field " + f.Name + " is under field " + prefix)
			}
		}
	}
	return s
}

func (s *Set) Fields() []Field {
	return slices.Clone(s.fields)
}

func (s *Set) visible(hidden []string) []Field {
	out := make([]Field, 0, len(s.fields))
	for _, f := range s.fields {
		if !slices.Contains(hidden, f.Name) {
			out = append(out, f)
		}
	}
	return out
}

func (s *Set) lookup(name string, hidden []string) (Field, bool) {
	f, ok := s.byName[name]
	if !ok || slices.Contains(hidden, name) {
		return Field{}, false
	}
	return f, true
}

func names(fields []Field) string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = f.Name
	}
	return strings.Join(out, ", ")
}

func (s *Set) Where(expr string, hidden ...string) (string, error) {
	if strings.TrimSpace(expr) == "" {
		return "", nil
	}
	if utf8.RuneCountInString(expr) > MaxLength {
		return "", listing.Invalid("filter", "longer than %d characters", MaxLength)
	}
	res, err := flyql.Parse(expr)
	if err != nil {
		return "", listing.Invalid("filter", "%s", err.Error())
	}
	if err := s.resolve(res.Root, hidden); err != nil {
		return "", err
	}
	where, err := pggen.ToSQLWhere(res.Root, columnTree(s.visible(hidden)))
	if err != nil {
		return "", listing.Invalid("filter", "%s", err.Error())
	}
	return strings.TrimSpace(where), nil
}

func (s *Set) resolve(node *flyql.Node, hidden []string) error {
	if node == nil {
		return nil
	}
	if e := node.Expression; e != nil {
		f, ok := s.fieldOf(e.Key.Segments, hidden)
		if !ok {
			return listing.Invalid("filter", "unknown field %q; known: %s", strings.Join(e.Key.Segments, "."), names(s.visible(hidden)))
		}
		if f.Values != nil {
			if err := translate(f, e); err != nil {
				return err
			}
		}
	}
	if err := s.resolve(node.Left, hidden); err != nil {
		return err
	}
	return s.resolve(node.Right, hidden)
}

func (s *Set) fieldOf(segments []string, hidden []string) (Field, bool) {
	for i := len(segments); i > 0; i-- {
		if f, ok := s.lookup(strings.Join(segments[:i], "."), hidden); ok {
			return f, true
		}
	}
	return Field{}, false
}

type columnNode struct {
	def      pggen.ColumnDef
	order    []string
	children map[string]*columnNode
}

func (n *columnNode) child(name string) *columnNode {
	if c, ok := n.children[name]; ok {
		return c
	}
	c := &columnNode{def: pggen.ColumnDef{Name: name}, children: map[string]*columnNode{}}
	n.children[name] = c
	n.order = append(n.order, name)
	return c
}

func (n *columnNode) build() pggen.ColumnDef {
	def := n.def
	for _, name := range n.order {
		def.Children = append(def.Children, n.children[name].build())
	}
	return def
}

func columnTree(fields []Field) map[string]*pggen.Column {
	root := &columnNode{children: map[string]*columnNode{}}
	for _, f := range fields {
		node := root
		for _, part := range strings.Split(f.Name, ".") {
			node = node.child(part)
		}
		node.def.Type, node.def.RawIdentifier = f.Type, f.identifier()
	}
	out := make(map[string]*pggen.Column, len(root.order))
	for _, name := range root.order {
		out[name] = pggen.NewColumn(root.children[name].build())
	}
	return out
}

func translate(f Field, e *flyql.Expression) error {
	switch e.Operator {
	case flyql.OpTruthy:
		return nil
	case flyql.OpEquals, flyql.OpNotEquals:
		v, err := enumValue(f, e.Value, e.ValueType)
		if err != nil {
			return err
		}
		e.Value = v
	case flyql.OpIn, flyql.OpNotIn:
		for i, raw := range e.Values {
			kind := literal.String
			if i < len(e.ValuesTypes) {
				kind = e.ValuesTypes[i]
			}
			v, err := enumValue(f, raw, kind)
			if err != nil {
				return err
			}
			e.Values[i] = v
		}
	default:
		return listing.Invalid("filter", "%s: only =, !=, in and not in compare a value of this kind", f.Name)
	}
	return nil
}

func enumValue(f Field, raw any, kind literal.LiteralKind) (string, error) {
	name, ok := raw.(string)
	if !ok || kind != literal.String {
		return "", listing.Invalid("filter", "%s: the value must be quoted, one of: %s", f.Name, strings.Join(f.EnumValues(), ", "))
	}
	v, ok := f.Values[name]
	if !ok {
		return "", listing.Invalid("filter", "%s: unknown value %q; allowed: %s", f.Name, name, strings.Join(f.EnumValues(), ", "))
	}
	return v, nil
}

type Order struct {
	Column string
	Desc   bool
}

func (s *Set) OrderBy(expr string, hidden ...string) (Order, bool, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return Order{}, false, nil
	}
	if strings.Contains(expr, ",") {
		return Order{}, false, listing.Invalid("order_by", "only one field can be ordered by")
	}
	parts := strings.Fields(expr)
	desc := false
	switch {
	case len(parts) == 2 && parts[1] == "desc":
		desc = true
	case len(parts) != 1:
		return Order{}, false, listing.Invalid("order_by", `must be a field name, optionally followed by " desc"`)
	}
	f, ok := s.lookup(parts[0], hidden)
	if !ok {
		return Order{}, false, listing.Invalid("order_by", "unknown field %q; known: %s", parts[0], names(s.sortable(hidden)))
	}
	if !f.Scalar() {
		return Order{}, false, listing.Invalid("order_by", "cannot order by %s; known: %s", f.Name, names(s.sortable(hidden)))
	}
	return Order{Column: f.identifier(), Desc: desc}, true, nil
}

type Query struct {
	Where       string
	OrderColumn string
	Desc        bool
	Ordered     bool
}

func (s *Set) Compile(filter, orderBy string, hidden ...string) (Query, error) {
	where, err := s.Where(filter, hidden...)
	if err != nil {
		return Query{}, err
	}
	order, ok, err := s.OrderBy(orderBy, hidden...)
	if err != nil {
		return Query{}, err
	}
	return Query{Where: where, OrderColumn: order.Column, Desc: order.Desc, Ordered: ok}, nil
}

func (q Query) DescOr(fallback bool) bool {
	if q.Ordered {
		return q.Desc
	}
	return fallback
}

func (s *Set) sortable(hidden []string) []Field {
	var out []Field
	for _, f := range s.visible(hidden) {
		if f.Scalar() {
			out = append(out, f)
		}
	}
	return out
}
