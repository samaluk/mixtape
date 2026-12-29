package web_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	mcrypto "github.com/n0mahd/mixtape/internal/crypto"
	"github.com/n0mahd/mixtape/internal/hubapi"
	"github.com/n0mahd/mixtape/internal/store"
)

func TestWebGitHubSkillDiscoverUsesKeystoreToken(t *testing.T) {
	const bearerFixture = "test-bearer-value-web-private-repo" // #nosec G101 -- synthetic test fixture
	blobBytes := []byte("---\nname: priv\ndescription: Private org skill.\n---\nHello.\n")
	blobSHA := store.GitBlobSHA(blobBytes)
	blobBody := base64.StdEncoding.EncodeToString(blobBytes)

	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+bearerFixture {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/git/trees/"):
			if _, err := w.Write([]byte(`{"sha":"` + blobSHA + `","tree":[{"path":"skills/priv/SKILL.md","type":"blob","sha":"` + blobSHA + `","size":56}]}`)); err != nil {
				t.Error(err)
			}
		case strings.Contains(r.URL.Path, "/git/blobs/"):
			if _, err := w.Write([]byte(`{"encoding":"base64","content":"` + blobBody + `"}`)); err != nil {
				t.Error(err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()

	env := newTestHub(t)
	env.enrolAndSignIn()
	env.state.WithGitHubAPIBase(gh.URL)

	// 1. Without a token in keystore, discover returns 502 with the github-token hint.
	r, body := env.postForm("/skills/add-github/discover", url.Values{
		"repo":   {"acme/private-skills"},
		"target": {"global"},
	})
	if r.StatusCode != http.StatusBadGateway || !strings.Contains(body, hubapi.GitHubTokenSecretKey) {
		t.Fatalf("unauthenticated discover: status=%d body=%s", r.StatusCode, body)
	}

	// 2. With github-token stored in the hub keystore, discover succeeds and never echoes the token.
	if err := env.state.Gateway.Keystore().Set(hubapi.GitHubTokenSecretKey, mcrypto.NewSecretBytes([]byte(bearerFixture))); err != nil {
		t.Fatalf("keystore set: %v", err)
	}
	r, body = env.postForm("/skills/add-github/discover", url.Values{
		"repo":   {"acme/private-skills"},
		"target": {"global"},
	})
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "priv") {
		t.Fatalf("authenticated discover: status=%d body=%s", r.StatusCode, body)
	}
	if strings.Contains(body, bearerFixture) {
		t.Fatalf("response body leaked secret token")
	}
}

func TestWebAndDesktopGitHubTokenUI(t *testing.T) {
	const bearerFixture = "test-ui-github-token-never-echo" // #nosec G101 -- synthetic test fixture
	env := newTestHub(t)
	env.enrolAndSignIn()

	// 1. Web Hub page starts showing Public repos only.
	r, body := env.do(http.MethodGet, "/skills/add-github", nil, nil)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "Public repos only") {
		t.Fatalf("GET /skills/add-github initial: status=%d body=%s", r.StatusCode, body)
	}

	// 2. Desktop /api/ui/screen includes the github-auth section without a Remove button yet.
	r, screenBody := env.do(http.MethodGet, "/api/ui/screen?path=/skills/add-github", nil, nil)
	if r.StatusCode != http.StatusOK || !strings.Contains(screenBody, `"id":"github-auth"`) || strings.Contains(screenBody, `"drop_mcp_secret"`) {
		t.Fatalf("GET /api/ui/screen initial: status=%d body=%s", r.StatusCode, screenBody)
	}

	// 3. POST /skills/add-github/token without passkey grant fails closed (403).
	r, _ = env.postForm("/skills/add-github/token", url.Values{
		"name":  {hubapi.GitHubTokenSecretKey},
		"value": {bearerFixture},
	})
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /skills/add-github/token without grant: got %d, want 403", r.StatusCode)
	}

	// 4. With valid passkey grant, POST saves the token and redirects without echoing the secret.
	sessKey, ok := env.state.Writer.Auth.SessionKey(http.Header{"Cookie": {env.cookie}})
	if !ok {
		t.Fatal("expected valid session key")
	}
	grant := env.state.Writer.Auth.Grant(sessKey, "set_key").Expose()
	r, postBody := env.postForm("/skills/add-github/token", url.Values{
		"name":  {hubapi.GitHubTokenSecretKey},
		"value": {bearerFixture},
		"grant": {grant},
	})
	if r.StatusCode != http.StatusOK || !strings.Contains(postBody, `"/skills/add-github?token=saved#github-auth"`) {
		t.Fatalf("POST /skills/add-github/token with grant: status=%d body=%s", r.StatusCode, postBody)
	}
	if strings.Contains(postBody, bearerFixture) {
		t.Fatalf("POST response leaked secret token")
	}
	if !env.state.HasGitHubToken() {
		t.Fatal("expected HasGitHubToken() == true after save")
	}

	// 5. Web Hub and Desktop screen now reflect Token saved + Remove action (never leaking value).
	r, body = env.do(http.MethodGet, "/skills/add-github?token=saved", nil, nil)
	if r.StatusCode != http.StatusOK || !strings.Contains(body, "Token saved") || strings.Contains(body, bearerFixture) {
		t.Fatalf("GET /skills/add-github after save: status=%d", r.StatusCode)
	}
	r, screenBody = env.do(http.MethodGet, "/api/ui/screen?path=/skills/add-github", nil, nil)
	if r.StatusCode != http.StatusOK || !strings.Contains(screenBody, `"drop_mcp_secret"`) || strings.Contains(screenBody, bearerFixture) {
		t.Fatalf("GET /api/ui/screen after save: status=%d body=%s", r.StatusCode, screenBody)
	}

	// 6. Remove token requires fresh drop_key grant, then clears keystore.
	r, _ = env.postForm("/skills/add-github/token/remove", url.Values{})
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("POST /skills/add-github/token/remove without grant: got %d, want 403", r.StatusCode)
	}
	dropGrant := env.state.Writer.Auth.Grant(sessKey, "drop_key:"+hubapi.GitHubTokenSecretKey).Expose()
	r, dropBody := env.postForm("/skills/add-github/token/remove", url.Values{"grant": {dropGrant}})
	if r.StatusCode != http.StatusOK || !strings.Contains(dropBody, `"/skills/add-github?token=removed#github-auth"`) {
		t.Fatalf("POST /skills/add-github/token/remove with grant: status=%d body=%s", r.StatusCode, dropBody)
	}
	if env.state.HasGitHubToken() {
		t.Fatal("expected HasGitHubToken() == false after remove")
	}
}
