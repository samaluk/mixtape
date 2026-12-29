package hubapi

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// GitHubTokenSecretKey is the optional hub keystore key holding a read-only GitHub token
// (e.g. a fine-grained PAT with Contents: Read-only) used to import and update skills
// from private GitHub repositories.
const GitHubTokenSecretKey = "github-token"

// HasGitHubToken reports whether GitHubTokenSecretKey is currently stored in the hub
// keystore without reading or decrypting the secret value.
func (s *State) HasGitHubToken() bool {
	if s == nil || s.Gateway == nil || s.Gateway.Keystore() == nil {
		return false
	}
	names, err := s.Gateway.Keystore().List()
	if err != nil {
		return false
	}
	for _, n := range names {
		if n == GitHubTokenSecretKey {
			return true
		}
	}
	return false
}

func (s *State) effectiveGitHubAPIBase() string {
	base := strings.TrimRight(strings.TrimSpace(s.GitHubAPIBase), "/")
	if base == "" {
		return "https://api.github.com"
	}
	return base
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil || a.Host == "" || b.Host == "" {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// NewGitHubRequest builds an HTTP request to endpoint with Mixtape's GitHub API headers
// and, when a non-empty "github-token" secret is stored in the hub keystore and endpoint
// matches the configured GitHubAPIBase origin, attaches `Authorization: Bearer <token>`.
// The keystore buffer is wiped before returning; the token value is never logged or returned.
func (s *State) NewGitHubRequest(ctx context.Context, method, endpoint string) (*http.Request, bool, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil) // #nosec G704 -- GitHubFetchClient enforces allowlisted host/redirects
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "mixtape-hub")

	if s == nil || s.Gateway == nil || s.Gateway.Keystore() == nil {
		return req, false, nil
	}
	baseURL, bErr := url.Parse(s.effectiveGitHubAPIBase())
	if bErr != nil || !sameOrigin(req.URL, baseURL) {
		return req, false, nil
	}
	sb, found, kErr := s.Gateway.Keystore().Get(GitHubTokenSecretKey)
	if kErr != nil || !found || sb == nil {
		return req, false, nil
	}
	defer sb.Zero()

	trimmed := bytes.TrimSpace(sb.Bytes())
	if len(trimmed) == 0 {
		return req, false, nil
	}
	req.Header.Set("Authorization", "Bearer "+string(trimmed))
	return req, true, nil
}

// GitHubHTTPStatusError formats a non-200 GitHub API status without ever echoing credentials.
func GitHubHTTPStatusError(status int, what string, authenticated bool) error {
	base := fmt.Sprintf("github returned HTTP %d %s", status, what)
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		if authenticated {
			return fmt.Errorf("%s (check the %q secret in the hub keystore)", base, GitHubTokenSecretKey)
		}
		return fmt.Errorf("%s (for private repositories, store a read-only token in the hub keystore as %q)", base, GitHubTokenSecretKey)
	case http.StatusNotFound:
		if !authenticated {
			return fmt.Errorf("%s (for private repositories, store a read-only token in the hub keystore as %q)", base, GitHubTokenSecretKey)
		}
	}
	return fmt.Errorf("%s", base)
}
