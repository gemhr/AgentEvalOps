package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"agentevalops/go-backend/internal/asset"
)

const WorkspaceScheme = "AgentCore "

// WorkspaceClaims describes a single request delegated by the trusted Workspace.
type WorkspaceClaims struct {
	Audience     string `json:"aud"`
	User         string `json:"sub"`
	Tenant       string `json:"tenant"`
	Space        string `json:"space"`
	Organization string `json:"organization"`
	Project      string `json:"project"`
	Manage       bool   `json:"manage"`
	Method       string `json:"method"`
	Path         string `json:"path"`
	BodySHA256   string `json:"body_sha256"`
	Command      string `json:"command"`
	Issued       int64  `json:"iat"`
	Expires      int64  `json:"exp"`
}

func (c WorkspaceClaims) MatchesWrite(raw []byte, command string) bool {
	digest := sha256.Sum256(raw)
	return c.BodySHA256 == hex.EncodeToString(digest[:]) && c.Command == command
}

func VerifyWorkspace(key []byte, token, method, path string, now time.Time) (WorkspaceClaims, error) {
	var claims WorkspaceClaims
	data, sig, ok := strings.Cut(token, ".")
	if len(key) < 32 || len(token) > 2048 || !ok {
		return claims, ErrUnauthenticated
	}
	signature, err := base64.RawURLEncoding.DecodeString(sig)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		return claims, ErrUnauthenticated
	}
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil || json.Unmarshal(raw, &claims) != nil || claims.Audience != "agentevalops-workspace-v1" ||
		!asset.ValidID(claims.User) || !asset.ValidID(claims.Space) || !asset.ValidID(claims.Organization) ||
		!asset.ValidID(claims.Project) || len(claims.Tenant) == 0 || len(claims.Tenant) > 64 ||
		claims.Method != method || claims.Path != path || claims.Issued < now.Unix()-30 ||
		claims.Issued > now.Unix()+5 || claims.Expires <= now.Unix() || claims.Expires > claims.Issued+30 {
		return WorkspaceClaims{}, ErrUnauthenticated
	}
	return claims, nil
}

func (c WorkspaceClaims) Principal() Principal {
	return Principal{ID: c.User, Type: "HUMAN", OrganizationID: c.Organization, AuthMethod: "AGENTCORE_WORKSPACE"}
}

func (c WorkspaceClaims) Allows(capability Capability) bool {
	switch capability {
	case Read:
		return c.Method == "GET"
	case Review, Adjudicate, PublishGolden:
		// 委托仅限定路由。项目角色由 ProductIdentity.Authorize 每次重新查询。
		return strings.HasPrefix(c.Path, "/api/v1/projects/"+c.Project+"/reviews/") || c.Path == "/api/v1/projects/"+c.Project+"/reviews" && (c.Method == "GET" || c.Manage)
	case ManagePolicy:
		return c.Manage && (c.Method == "POST" || strings.HasPrefix(c.Path, "/api/v1/projects/"+c.Project+"/calibrations/"))
	case Write, PublishDataset, Execute, RunGate:
		return c.Manage && c.Method == "POST"
	default:
		return false
	}
}
