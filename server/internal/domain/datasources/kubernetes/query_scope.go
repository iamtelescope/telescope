package kubernetes

import (
	flyql "github.com/iamtelescope/flyql/golang/v2"
	"github.com/iamtelescope/flyql/golang/v2/literal"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
)

var streamColumns = map[string]struct{}{
	"context":     {},
	"namespace":   {},
	"pod":         {},
	"container":   {},
	"node":        {},
	"status":      {},
	"labels":      {},
	"annotations": {},
}

var rowColumns = map[string]struct{}{
	"time":     {},
	"body":     {},
	"severity": {},
}

const streamColumnNames = "context, namespace, pod, container, node, status, labels or annotations"

func streamCondition(n *flyql.Node) *flyql.Node {
	cond, _ := streamPart(n)
	return cond
}

func streamPart(n *flyql.Node) (*flyql.Node, bool) {
	if n == nil {
		return nil, false
	}
	if n.Expression != nil {
		if !streamExpression(n.Expression) {
			return nil, false
		}
		return n, true
	}
	var cond *flyql.Node
	exact := false
	switch {
	case n.Left == nil:
		cond, exact = streamPart(n.Right)
	case n.Right == nil:
		cond, exact = streamPart(n.Left)
	default:
		left, leftExact := streamPart(n.Left)
		right, rightExact := streamPart(n.Right)
		exact = leftExact && rightExact
		switch {
		case left != nil && right != nil:
			cond = flyql.NewBranchNode(n.BoolOperator, left, right)
		case n.BoolOperator == flyql.BoolOpAnd && left != nil:
			cond = left
		case n.BoolOperator == flyql.BoolOpAnd:
			cond = right
		}
	}
	if cond == nil {
		return nil, false
	}
	if !n.Negated {
		return cond, exact
	}
	if !exact {
		return nil, false
	}
	negated := *cond
	negated.Negated = !cond.Negated
	return &negated, true
}

func streamExpression(e *flyql.Expression) bool {
	if len(e.Key.Segments) == 0 {
		return false
	}
	if _, ok := streamColumns[e.Key.Segments[0]]; !ok {
		return false
	}
	if !streamValue(e.Value, e.ValueType) {
		return false
	}
	for i, kind := range e.ValuesTypes {
		if i < len(e.Values) && !streamValue(e.Values[i], kind) {
			return false
		}
	}
	return true
}

func streamValue(value any, kind literal.LiteralKind) bool {
	switch kind {
	case literal.Function, literal.Parameter:
		return false
	case literal.Column:
		name, ok := value.(string)
		if !ok {
			return false
		}
		_, isRowColumn := rowColumns[flymatcher.NewKey(name).Value]
		return !isRowColumn
	}
	return true
}

func streamData(s store.K8sPodContainer) map[string]any {
	return map[string]any{
		"context":     s.Context,
		"namespace":   s.Namespace,
		"pod":         s.Pod,
		"container":   s.Container,
		"node":        s.Node,
		"labels":      datasources.StringMapValue(decodeStringMap(s.Labels)),
		"annotations": datasources.StringMapValue(decodeStringMap(s.Annotations)),
		"status":      s.Phase,
	}
}

func narrowStreams(streams []store.K8sPodContainer, cond *flyql.Node) []store.K8sPodContainer {
	if cond == nil {
		return streams
	}
	evaluator := flymatcher.NewEvaluator()
	out := make([]store.K8sPodContainer, 0, len(streams))
	for _, s := range streams {
		match, err := evaluator.Evaluate(cond, flymatcher.NewRecord(streamData(s)))
		if err != nil || match {
			out = append(out, s)
		}
	}
	return out
}
