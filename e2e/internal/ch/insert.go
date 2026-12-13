package ch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// InsertGzip streams a gzip-compressed body into ClickHouse under the given
// INSERT statement.
//
// Separate from Exec because the two put the pieces in opposite places: Exec
// sends the query as the body, while a bulk insert sends the query in the URL
// and the data as the body. Handing ClickHouse the compressed bytes and letting
// it decompress means the rows are never expanded in this process.
func InsertGzip(ctx context.Context, host string, port int, user, password, query string, gzipped []byte) error {
	q := url.Values{}
	q.Set("user", user)
	q.Set("password", password)
	q.Set("query", query)
	endpoint := fmt.Sprintf("http://%s:%d/?%s", host, port, q.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(gzipped))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Encoding", "gzip")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		text := strings.TrimSpace(string(body))
		if text == "" {
			text = resp.Status
		}
		return fmt.Errorf("clickhouse %d: %s", resp.StatusCode, text)
	}
	return nil
}
