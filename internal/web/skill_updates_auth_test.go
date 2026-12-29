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
