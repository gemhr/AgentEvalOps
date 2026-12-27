//go:build integration

package postgres_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"agentevalops/go-backend/internal/asset"
	"agentevalops/go-backend/internal/identity"
)

func TestWorkspaceDelegationHTTPMembership(t *testing.T) {
	x := g8(t)
	x.api.WorkspaceKey = []byte(strings.Repeat("workspace-integration-key", 2))
	check := func(claim identity.WorkspaceClaims, tokenPath, method string, want int) {
		t.Helper()
		claim.Path = tokenPath
		claim.Method = method
		claim.Audience = "agentevalops-workspace-v1"
		claim.Issued = time.Now().Unix()
		claim.Expires = claim.Issued + 25
		raw, err := json.Marshal(claim)
		mustG7(t, err)
		data := base64.RawURLEncoding.EncodeToString(raw)
		mac := hmac.New(sha256.New, x.api.WorkspaceKey)
		mac.Write([]byte(data))
		req, err := http.NewRequest(method, x.server.URL+tokenPath, nil)
		mustG7(t, err)
		req.Header.Set("Authorization", identity.WorkspaceScheme+data+"."+base64.RawURLEncoding.EncodeToString(mac.Sum(nil)))
		res, err := http.DefaultClient.Do(req)
		mustG7(t, err)
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("%s %s: got %d want %d", method, tokenPath, res.StatusCode, want)
		}
	}
	path := "/api/v1/projects/" + x.s.ProjectID
	claims := identity.WorkspaceClaims{
		User: x.principals["reader"].ID, Organization: x.s.OrganizationID, Project: x.s.ProjectID,
		Tenant: "synth", Space: asset.NewID(), Manage: true,
	}
	check(claims, path+"/datasets", "GET", 200)
	check(claims, path+"/runs", "POST", 403) // Go Capability remains authoritative.
	changedWrite := claims
	changedWrite.User = x.principals["judge"].ID
	check(changedWrite, path+"/datasets", "POST", 401) // Signed metadata alone cannot authorize a different body.
	wrongProject := claims
	wrongProject.Project = asset.NewID()
	check(wrongProject, path+"/datasets", "GET", 404)
	wrongOrg := claims
	wrongOrg.Organization = asset.NewID()
	check(wrongOrg, path+"/datasets", "GET", 404)
	_, err := x.db.pool.Exec(context.Background(),
		"DELETE FROM product_project_memberships WHERE project_id=$1 AND principal_id=$2", claims.Project, claims.User)
	mustG7(t, err)
	check(claims, path+"/datasets", "GET", 404)
}
