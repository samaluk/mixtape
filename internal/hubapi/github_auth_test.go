package hubapi

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	mcrypto "github.com/n0mahd/mixtape/internal/crypto"
	"github.com/n0mahd/mixtape/internal/store"
)

func TestGitHubAuthUsesKeystoreAndNeverLeaksToken(t *testing.T) {
	const bearerFixture = "test-bearer-value-hubapi-private-repo" // #nosec G101 -- synthetic test fixture
	blobBytes := []byte("---\nname: priv\n---\nhello\n")
	blobSHA := store.GitBlobSHA(blobBytes)
	blobBody := base64.StdEncoding.EncodeToString(blobBytes)

	var seenAuth []string
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		seenAuth = append(seenAuth, auth)
		if auth != "Bearer "+bearerFixture {
			if auth == "" {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/git/trees/"):
			if _, err := w.Write([]byte(`{"sha":"` + blobSHA + `","tree":[{"path":"skills/priv/SKILL.md","type":"blob","sha":"` + blobSHA + `","size":24}]}`)); err != nil {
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

	th := newTestHub(t, Access{Mode: AccessModePasskeyOnly})
	th.state.WithGitHubAPIBase(gh.URL)

	// 1. Without a token in keystore, private repo returns 404 with keystore hint.
	if _, err := th.state.adminFetchGHTree(t.Context(), "acme", "private-skills", "main"); err == nil || !strings.Contains(err.Error(), GitHubTokenSecretKey) {
		t.Fatalf("unauthenticated fetch error = %v, want hint mentioning %q", err, GitHubTokenSecretKey)
	}
	if len(seenAuth) != 1 || seenAuth[0] != "" {
		t.Fatalf("expected no Authorization header without keystore token, got %q", seenAuth)
	}

	// 2. Store a wrong token and confirm error never echoes the token value.
	const wrongBearer = "test-wrong-bearer-never-echo" // #nosec G101 -- synthetic test fixture
	if err := th.state.Gateway.Keystore().Set(GitHubTokenSecretKey, mcrypto.NewSecretBytes([]byte(wrongBearer))); err != nil {
		t.Fatalf("keystore set wrong: %v", err)
	}
	if _, err := th.state.adminFetchGHTree(t.Context(), "acme", "private-skills", "main"); err == nil {
		t.Fatalf("expected 401 error with wrong token")
	} else if strings.Contains(err.Error(), wrongBearer) {
		t.Fatalf("error leaked secret token: %v", err)
	}

	// 3. Store valid token and verify tree + blob succeed.
	if err := th.state.Gateway.Keystore().Set(GitHubTokenSecretKey, mcrypto.NewSecretBytes([]byte(bearerFixture))); err != nil {
		t.Fatalf("keystore set valid: %v", err)
	}
	tree, err := th.state.adminFetchGHTree(t.Context(), "acme", "private-skills", "main")
	if err != nil {
		t.Fatalf("authenticated tree fetch failed: %v", err)
	}
	if len(tree.Tree) != 1 || tree.Tree[0].Path != "skills/priv/SKILL.md" {
		t.Fatalf("unexpected tree: %+v", tree)
	}
	var total int64
	raw, err := th.state.adminFetchGHBlob(t.Context(), "acme", "private-skills", blobSHA, &total)
	if err != nil {
		t.Fatalf("authenticated blob fetch failed: %v", err)
	}
	if !strings.Contains(string(raw), "name: priv") {
		t.Fatalf("unexpected blob content: %q", string(raw))
	}

	// 4. Cross-origin URL must NEVER receive the Authorization header.
	otherReq, authed, err := th.state.NewGitHubRequest(t.Context(), http.MethodGet, "https://evil.example.com/repos/acme/private-skills")
	if err != nil {
		t.Fatalf("NewGitHubRequest cross-origin: %v", err)
	}
	if authed || otherReq.Header.Get("Authorization") != "" {
		t.Fatalf("cross-origin request received Authorization header (authed=%v)", authed)
	}
}
