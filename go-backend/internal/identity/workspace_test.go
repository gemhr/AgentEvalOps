package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"agentevalops/go-backend/internal/asset"
)

func TestWorkspaceDelegationScopeAndExpiry(t *testing.T) {
	now := time.Unix(1000, 0)
	key := []byte("test-only-workspace-secret-not-for-deploy")
	claims := WorkspaceClaims{
		Audience: "agentevalops-workspace-v1", User: asset.NewID(), Tenant: "tenant",
		Space: asset.NewID(), Organization: asset.NewID(), Project: asset.NewID(),
		Manage: true, Method: "POST", Path: "/api/v1/projects/scoped/runs",
		Issued: now.Unix(), Expires: now.Add(25 * time.Second).Unix(),
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	data := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	token := data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	valid, err := VerifyWorkspace(key, token, claims.Method, claims.Path, now)
	if err != nil || valid.Principal().ID != claims.User || !valid.Allows(Execute) || valid.Allows(ManageAPIKey) {
		t.Fatal("incorrect delegated identity or permissions")
	}
	valid.Manage = false
	if valid.Allows(Execute) {
		t.Fatal("reader granted execute")
	}
	for _, tc := range []struct {
		token, method, path string
		now                 time.Time
	}{
		{"X" + token, claims.Method, claims.Path, now},
		{token, "GET", claims.Path, now},
		{token, claims.Method, claims.Path + "?cursor=1", now},
		{token, claims.Method, claims.Path, now.Add(26 * time.Second)},
	} {
		if _, err := VerifyWorkspace(key, tc.token, tc.method, tc.path, tc.now); !errors.Is(err, ErrUnauthenticated) {
			t.Fatal("invalid delegation unexpectedly accepted")
		}
	}
}
