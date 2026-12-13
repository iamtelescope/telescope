package weblist

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/response"
)

type Params struct {
	Search string
	Sort   listing.Sort
	Page   listing.Page
}

type Page[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func NewPage[S, T any](in listing.Result[S], convert func(S) T) Page[T] {
	items := make([]T, 0, len(in.Items))
	for _, it := range in.Items {
		items = append(items, convert(it))
	}
	return Page[T]{Items: items, Total: in.Total}
}

func Parse(c *gin.Context) (Params, error) {
	limit, err := intParam(c, "limit")
	if err != nil {
		return Params{}, err
	}
	offset, err := intParam(c, "offset")
	if err != nil {
		return Params{}, err
	}
	var desc bool
	switch order := c.Query("order"); order {
	case "", "asc":
	case "desc":
		desc = true
	default:
		return Params{}, listing.Invalid("order", "must be asc or desc")
	}
	return Params{
		Search: c.Query("q"),
		Sort:   listing.Sort{Key: c.Query("sort"), Desc: desc},
		Page:   listing.Page{Limit: limit, Offset: offset},
	}, nil
}

func intParam(c *gin.Context, name string) (int, error) {
	raw := c.Query(name)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, listing.Invalid(name, "must be an integer")
	}
	return n, nil
}

func RespondInvalid(c *gin.Context, err error) bool {
	var inv *listing.InvalidError
	if !errors.As(err, &inv) {
		return false
	}
	c.JSON(http.StatusOK, response.New().MarkFailedMessage(inv.Error()))
	return true
}
