package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"agentevalops/go-backend/internal/asset"
	ev "agentevalops/go-backend/internal/evaluation"
)

const WorkspaceTargetID = "workspace-agentcore-http"
const WorkspaceTargetKind = "WORKSPACE_AGENTCORE"
const WorkspaceTargetVersion = "workspace-agentcore.v1"
const workspacePath = "/internal/workspace-evaluation/v1"

type WorkspaceTarget struct {
	config LocalAgentConfig
	client *http.Client
}

func NewWorkspaceTarget(config LocalAgentConfig) (*WorkspaceTarget, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	origin, err := url.Parse(config.BaseURL)
	if err != nil || (origin.Path != "" && origin.Path != "/") ||
		(origin.Scheme != "https" && origin.Hostname() != "127.0.0.1" && origin.Hostname() != "::1") {
		return nil, asset.ErrInvalid
	}
	client, err := newClient(config.HTTP)
	if err != nil {
		return nil, err
	}
	return &WorkspaceTarget{config, client}, nil
}

func (t *WorkspaceTarget) Close() { t.client.CloseIdleConnections() }

type workspaceResult struct {
	Asset       asset.JSON `json:"asset,omitempty"`
	Frame       string     `json:"frame,omitempty"`
	Loads       asset.JSON `json:"loads,omitempty"`
	Status      string     `json:"status"`
	Run         string     `json:"run_id"`
	Trace       string     `json:"trace_id"`
	PlatformRun string     `json:"platform_run_id"`
	WorkflowRun string     `json:"workflow_run_id"`
	Answer      *string    `json:"answer"`
	Digest      string     `json:"artifact_digest"`
	Tools       asset.JSON `json:"tools"`
	Models      asset.JSON `json:"models"`
}

func (t *WorkspaceTarget) Execute(parent context.Context, s ev.Scope, q ev.Request) (ev.Outcome, error) {
	out := ev.Outcome{Kind: ev.Failure, RequestID: q.ID, RemoteID: q.AttemptID, Protocol: WorkspaceTargetVersion,
		Source: "WORKSPACE_AGENTCORE", DispatchCertainty: "NOT_DISPATCHED", TerminalCertainty: "NOT_DISPATCHED",
		ErrorCategory: "INVALID_TARGET", Reason: "当前配置无法执行此冻结目标"}
	var input, config map[string]asset.JSON
	var query, project, version, runtimeRevision string
	var selected map[string]asset.JSON
	key := []byte(os.Getenv(t.config.TokenEnv))
	timeout := (q.Target.TimeoutMilliseconds + 999) / 1000
	if q.Target.ID != WorkspaceTargetID || q.Target.Kind != WorkspaceTargetKind || q.Target.Version != WorkspaceTargetVersion ||
		q.Target.Config.Decode(&config) != nil || config["project"].Decode(&project) != nil || project != s.ProjectID ||
		config["version"].Decode(&version) != nil || version != WorkspaceTargetVersion ||
		config["runtime_revision"].Decode(&runtimeRevision) != nil || runtimeRevision == "" ||
		s.ProjectID != q.Case.Identity.ProjectID || q.Case.Case.Input.Decode(&input) != nil ||
		config["target"].Decode(&selected) != nil ||
		timeout < 1 || timeout > 120 || len(key) < 32 {
		return out, nil
	}
	if _, workflow := selected["workflow_id"]; workflow {
		var fixed bool
		if input["workflow_fixed_input"].Decode(&fixed) != nil || !fixed {
			return out, nil
		}
		query = "WORKFLOW_FIXED_INPUT"
	} else if input["query"].Decode(&query) != nil || query == "" {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(t.config.CallMilliseconds)*time.Millisecond)
	defer cancel()
	body := map[string]any{"config": q.Target.Config, "run": q.RunID, "attempt": q.AttemptID, "project": s.ProjectID,
		"case": q.Case.Identity.Ref.EntityID, "case_version": q.Case.Identity.Ref.Version,
		"timeout_seconds": timeout, "query": query}
	out.Kind, out.DispatchCertainty, out.TerminalCertainty = ev.Unknown, "MAY_HAVE_DISPATCHED", "UNCONFIRMED"
	out.ErrorCategory = "WORKSPACE_EXECUTION_UNCONFIRMED"
	out.Reason = "无法确认原 AgentCore Run 的执行结果"
	for ctx.Err() == nil {
		wire, status, e := t.poll(ctx, key, body)
		// 丢失回执后只按原身份对账，明确未找到时才允许同键再提交。
		if e != nil || status >= 500 {
			delete(body, "query")
		}
		if e == nil {
			switch status {
			case http.StatusOK:
				if wire.Run != q.AttemptID {
					return out, nil
				}
				switch wire.Status {
				case "PENDING":
					delete(body, "query")
				case "NOT_FOUND":
					body["query"] = query
				case "UNKNOWN":
					return out, nil
				case "FAILED", "CANCELLED":
					out.Kind, out.DispatchCertainty, out.TerminalCertainty = ev.Failure, "REMOTE_ACCEPTED", "REMOTE_CONFIRMED"
					if wire.Status == "CANCELLED" {
						out.Kind = ev.Cancelled
					}
					out.ErrorCategory = "WORKSPACE_EXECUTION_TERMINAL"
					out.Reason = "AgentCore 确认此 Run 已失败或取消"
					return out, nil
				case "SUCCEEDED":
					if requested, ok := config["asset"]; ok && (wire.Frame == "" || wire.PlatformRun != q.AttemptID || wire.Asset.Digest() != requested.Digest()) {
						return out, nil
					}
					if wire.Answer == nil || len(*wire.Answer) > 65536 || wire.Trace == "" ||
						wire.Digest != fmt.Sprintf("%x", sha256.Sum256([]byte(*wire.Answer))) {
						return out, nil
					}
					out.Kind, out.DispatchCertainty, out.TerminalCertainty = ev.Success, "REMOTE_ACCEPTED", "REMOTE_CONFIRMED"
					out.ErrorCategory = ""
					out.Reason = "AgentCore 确认执行成功"
					answer, _ := asset.Freeze(*wire.Answer)
					finalID := "final-answer://" + wire.Run
					receipt, _ := asset.Freeze(map[string]any{"schema_version": "final-answer-evidence.v1", "evidence_id": finalID,
						"run_id": wire.Run, "attempt_id": q.AttemptID, "media_type": "text/plain; charset=utf-8",
						"content_sha256": wire.Digest, "content": *wire.Answer})
					trace, _ := asset.Freeze(map[string]any{"agentcore_run_id": wire.PlatformRun, "trace_id": wire.Trace,
						"workflow_run_id": wire.WorkflowRun, "runtime_revision": runtimeRevision,
						"artifact_digest": wire.Digest, "models": wire.Models, "tools": wire.Tools,
						"asset": wire.Asset, "frame": wire.Frame, "loads": wire.Loads})
					artifact := binding(s, q, finalID, "artifact.v1", answer)
					out.Artifact = &artifact
					out.Evidence = []ev.Binding{binding(s, q, finalID, "final-answer-evidence.v1", receipt),
						binding(s, q, "trace://"+wire.Trace, "workspace-execution-evidence.v1", trace)}
					return out, nil
				default:
					return out, nil
				}
			case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity:
				out.ErrorCategory = "WORKSPACE_EXECUTION_REJECTED"
				return out, nil
			case http.StatusConflict:
				if wire.Status == "WORKSPACE_REQUEST_CONFLICT" {
					out.ErrorCategory = "WORKSPACE_REQUEST_CONFLICT"
					return out, nil
				}
				if wire.Status == "EVALUATION_TARGET_DRIFT" || wire.Status == "WORKFLOW_DEFINITION_DRIFT" {
					out.Kind, out.DispatchCertainty, out.TerminalCertainty = ev.Failure, "NOT_DISPATCHED", "NOT_DISPATCHED"
					out.ErrorCategory = "WORKSPACE_TARGET_UNAVAILABLE"
					out.Reason = "已冻结的目标版本不可用"
					return out, nil
				}
			}
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	return out, nil
}

func (t *WorkspaceTarget) poll(ctx context.Context, key []byte, body map[string]any) (workspaceResult, int, error) {
	var wire workspaceResult
	raw, err := asset.Freeze(body)
	if err != nil {
		return wire, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.config.BaseURL, "/")+workspacePath, nil)
	if err != nil {
		return wire, 0, err
	}
	post(req, raw.Bytes())
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(stamp + "."))
	mac.Write(raw.Bytes())
	req.Header.Set("X-Worker-Time", stamp)
	req.Header.Set("X-Worker-Signature", hex.EncodeToString(mac.Sum(nil)))
	response, err := t.client.Do(req)
	if err != nil {
		return wire, 0, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusConflict {
		if content, readErr := boundedBody(response.Body, 4096); readErr == nil {
			var envelope map[string]map[string]string
			if strict(content, &envelope) == nil {
				wire.Status = envelope["error"]["code"]
			}
		}
	}
	if response.StatusCode != http.StatusOK {
		return wire, response.StatusCode, nil
	}
	content, err := boundedBody(response.Body, t.config.MaxResponseBytes)
	if err != nil {
		return wire, 0, err
	}
	err = strict(content, &wire)
	return wire, response.StatusCode, err
}
