package datasources

import (
	"context"
	"encoding/json"
	"strings"
)

type MetadataKeyReader interface {
	KeysFromMetadata(column string) bool
	MetadataKeys(ctx context.Context, src SourceContext, connData json.RawMessage, column string, contextColumns map[string]any) (keys []string, truncated bool, err error)
}

func KeysFromMetadata(ds DataSource, column string) (MetadataKeyReader, bool) {
	r, ok := ds.(MetadataKeyReader)
	if !ok || !r.KeysFromMetadata(column) {
		return nil, false
	}
	return r, true
}

func HoldsKeys(typ string, jsonString bool) bool {
	t := strings.ToLower(typ)
	return jsonString || strings.Contains(t, "json") || strings.Contains(t, "map(")
}
