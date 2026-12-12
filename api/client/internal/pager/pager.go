package pager

import (
	"context"
	"errors"
	"iter"

	"google.golang.org/protobuf/proto"
)

var ErrStuck = errors.New("telescope: the server returned the same page token again")

type Response interface {
	GetNextPageToken() string
}

func Request[Req proto.Message](req Req) Req {
	m := req.ProtoReflect()
	if !m.IsValid() {
		return m.New().Interface().(Req)
	}
	return proto.Clone(req).(Req)
}

func All[Req proto.Message, Resp Response, T any](
	ctx context.Context,
	req Req,
	setToken func(Req, string),
	token func(Req) string,
	call func(context.Context, Req) (Resp, error),
	items func(Resp) []T,
) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		r := Request(req)
		for {
			resp, err := call(ctx, r)
			if err != nil {
				yield(zero, err)
				return
			}
			for _, item := range items(resp) {
				if !yield(item, nil) {
					return
				}
			}
			next := resp.GetNextPageToken()
			if next == "" {
				return
			}
			if next == token(r) {
				yield(zero, ErrStuck)
				return
			}
			setToken(r, next)
		}
	}
}
