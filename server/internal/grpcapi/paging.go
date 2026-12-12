package grpcapi

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/listing"
)

type pageToken struct {
	Offset      int    `json:"o"`
	Fingerprint string `json:"f"`
}

type listRequest struct {
	method   string
	size     int32
	token    string
	orderBy  string
	sortKeys map[string]string
	params   []string
}

type listPlan struct {
	Page        listing.Page
	Sort        listing.Sort
	fingerprint string
}

func fingerprint(method string, params []string) string {
	h := sha256.New()
	h.Write([]byte(method))
	for _, p := range params {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func encodePageToken(t pageToken) string {
	raw, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePageToken(s string) (pageToken, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return pageToken{}, false
	}
	var t pageToken
	if err := json.Unmarshal(raw, &t); err != nil || t.Offset < 0 || t.Fingerprint == "" {
		return pageToken{}, false
	}
	return t, true
}

func parseOrderBy(s string, keys map[string]string) (listing.Sort, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return listing.Sort{}, ""
	}
	if strings.Contains(s, ",") {
		return listing.Sort{}, "only one field can be ordered by"
	}
	parts := strings.Fields(s)
	desc := false
	switch {
	case len(parts) == 2 && parts[1] == "desc":
		desc = true
	case len(parts) != 1:
		return listing.Sort{}, `must be a field name, optionally followed by " desc"`
	}
	key, ok := keys[parts[0]]
	if !ok {
		return listing.Sort{}, "cannot order by " + parts[0]
	}
	return listing.Sort{Key: key, Desc: desc}, ""
}

func planList(r listRequest) (listPlan, error) {
	if r.size < 0 {
		return listPlan{}, invalidArgument(map[string]string{"page_size": "must not be negative"})
	}
	var sort listing.Sort
	if r.sortKeys != nil {
		var msg string
		if sort, msg = parseOrderBy(r.orderBy, r.sortKeys); msg != "" {
			return listPlan{}, invalidArgument(map[string]string{"order_by": msg})
		}
	}
	fp := fingerprint(r.method, append([]string{r.orderBy}, r.params...))
	offset := 0
	if r.token != "" {
		t, ok := decodePageToken(r.token)
		if !ok {
			return listPlan{}, invalidArgument(map[string]string{"page_token": "not a page token"})
		}
		if t.Fingerprint != fp {
			return listPlan{}, invalidArgument(map[string]string{"page_token": "the token belongs to a request with other parameters"})
		}
		offset = t.Offset
	}
	return listPlan{
		Page:        listing.Page{Limit: int(r.size), Offset: offset},
		Sort:        sort,
		fingerprint: fp,
	}, nil
}

func (p listPlan) next(items, total int) (nextPageToken string, totalSize int32) {
	end := p.Page.Offset + items
	if items == 0 || end >= total {
		return "", int32(total)
	}
	return encodePageToken(pageToken{Offset: end, Fingerprint: p.fingerprint}), int32(total)
}
