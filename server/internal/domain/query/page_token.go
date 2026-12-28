package query

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

var (
	ErrBadPageToken     = errors.New("not a page token")
	ErrForeignPageToken = errors.New("the token belongs to a request with other parameters")
)

type PageToken struct {
	From        int64  `json:"f"`
	To          int64  `json:"t"`
	Before      int64  `json:"b"`
	ViewVersion int    `json:"v,omitempty"`
	Fingerprint string `json:"p"`
}

type PageRequest struct {
	Source    string
	Query     *LogQuery
	SavedView string
	Start     string
	End       string
}

func Fingerprint(req PageRequest) string {
	params := []string{req.Source, req.Start, req.End}
	switch {
	case req.Query != nil:
		q := req.Query
		columns := "unset"
		if q.Columns != nil {
			columns = "set:" + *q.Columns
		}
		params = append(params, "query", q.Query, q.RawQuery, columns)
		values := q.contextValues()
		for _, k := range slices.Sorted(maps.Keys(values)) {
			params = append(params, k, contextText(values[k]))
		}
	case req.SavedView != "":
		params = append(params, "view", req.SavedView)
	default:
		params = append(params, "none")
	}
	h := sha256.New()
	h.Write([]byte("QueryLogs"))
	for _, p := range params {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func contextText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}

func EncodePageToken(next *Resume, fingerprint string) string {
	if next == nil {
		return ""
	}
	raw, _ := json.Marshal(PageToken{
		From:        next.Window.From.UnixNano(),
		To:          next.Window.To.UnixNano(),
		Before:      next.Before.UnixNano(),
		ViewVersion: next.ViewVersion,
		Fingerprint: fingerprint,
	})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func DecodePageToken(s, fingerprint string) (*Resume, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrBadPageToken
	}
	var t PageToken
	if err := json.Unmarshal(raw, &t); err != nil || t.Fingerprint == "" || t.From >= t.To || t.Before <= t.From || t.Before > t.To {
		return nil, ErrBadPageToken
	}
	if t.Fingerprint != fingerprint {
		return nil, ErrForeignPageToken
	}
	return &Resume{
		Window:      datasources.TimeRange{From: time.Unix(0, t.From).UTC(), To: time.Unix(0, t.To).UTC()},
		Before:      time.Unix(0, t.Before).UTC(),
		ViewVersion: t.ViewVersion,
	}, nil
}
