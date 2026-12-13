package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

const githubAPITimeout = 10 * time.Second

type githubProfile struct {
	ID        int64  `json:"id"`
	Login     string `json:"login"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
}

type orgMembership struct {
	State string `json:"state"`
}

func (h *Handler) fetchProfile(ctx context.Context, token string) (githubProfile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.apiBase+"/user", nil)
	if err != nil {
		return githubProfile{}, fmt.Errorf("github: build profile request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "telescope-server")

	resp, err := h.httpc.Do(req)
	if err != nil {
		return githubProfile{}, fmt.Errorf("github: profile fetch: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
		return githubProfile{}, fmt.Errorf("github: profile fetch returned status %d", resp.StatusCode)
	}

	var p githubProfile
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p); err != nil {
		return githubProfile{}, fmt.Errorf("github: decode profile: %w", err)
	}
	if p.ID == 0 || p.Login == "" {
		return githubProfile{}, errors.New("github: profile missing id or login")
	}

	p.Login = strings.TrimSpace(p.Login)
	if p.Login == "" {
		return githubProfile{}, errors.New("github: profile login is empty after trim")
	}
	if len(p.Login) > profileLoginMaxLen {
		return githubProfile{}, fmt.Errorf("github: profile login exceeds %d bytes", profileLoginMaxLen)
	}

	for _, r := range p.Login {
		if r < 0x20 || r == 0x7f {
			return githubProfile{}, errors.New("github: profile login contains control characters")
		}
	}
	return p, nil
}

const profileLoginMaxLen = 64

var errOrgNotMember = errors.New("github: user is not a member of any required organization")

func (h *Handler) verifyOrgMembership(ctx context.Context, token string, orgs []string) error {
	if len(orgs) == 0 {
		return nil
	}
	var (
		had5xx    bool
		first5xx  int
		notMember bool
	)
	for _, org := range orgs {
		ok, status, err := h.checkOneOrg(ctx, token, org)
		if err != nil {
			had5xx = true
			h.logger.LogAttrs(ctx, slog.LevelWarn, "github org membership transport error",
				slog.String("org", org), slog.String("error", err.Error()))
			continue
		}
		if ok {
			return nil
		}
		switch {
		case status >= 500:
			had5xx = true
			if first5xx == 0 {
				first5xx = status
			}
			h.logger.LogAttrs(ctx, slog.LevelWarn, "github org membership 5xx",
				slog.String("org", org), slog.Int("status", status))
		case status >= 400:
			notMember = true
		default:

			notMember = true
		}
	}
	if had5xx && !notMember {
		if first5xx == 0 {
			return errors.New("github: org membership check failed (all transport errors)")
		}
		return fmt.Errorf("github: org membership check failed (first upstream status %d)", first5xx)
	}
	return errOrgNotMember
}

func (h *Handler) checkOneOrg(ctx context.Context, token, org string) (bool, int, error) {
	url := h.apiBase + "/user/memberships/orgs/" + org
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "telescope-server")

	resp, err := h.httpc.Do(req)
	if err != nil {
		return false, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<14))
		return false, resp.StatusCode, nil
	}
	var m orgMembership
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<14)).Decode(&m); err != nil {
		return false, resp.StatusCode, nil
	}
	return m.State == "active", resp.StatusCode, nil
}
