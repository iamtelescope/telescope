package ch

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func Exec(ctx context.Context, host string, port int, user, password, query string) (string, error) {
	q := url.Values{}
	q.Set("user", user)
	q.Set("password", password)
	endpoint := fmt.Sprintf("http://%s:%d/?%s", host, port, q.Encode())

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(query))
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	text := strings.TrimSpace(string(body))
	if resp.StatusCode/100 != 2 {
		if text == "" {
			text = resp.Status
		}
		return "", fmt.Errorf("clickhouse %d: %s", resp.StatusCode, text)
	}
	return text, nil
}

func QueryRows(ctx context.Context, host string, port int, user, password, query string) ([][]string, error) {
	out, err := Exec(ctx, host, port, user, password, query)
	if err != nil {
		return nil, err
	}
	var rows [][]string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		rows = append(rows, strings.Split(line, "\t"))
	}
	return rows, nil
}
