// Package bootstrap 负责显式装配；fixture 模式必须由 caller 主动启用。
package bootstrap

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"

	"agentevalops/go-backend/internal/agentquality"
	"agentevalops/go-backend/internal/asset"
	"agentevalops/go-backend/internal/cigovernance"
	"agentevalops/go-backend/internal/evaluation"
	"agentevalops/go-backend/internal/metric"
	"agentevalops/go-backend/internal/provider"

	"agentevalops/go-backend/internal/postgres"
	"agentevalops/go-backend/internal/worker"
	"github.com/jackc/pgx/v5/pgxpool"
)

const WorkerSchema = "c13a00100001"

func Worker(ctx context.Context, url string, config worker.Config, fixtureOnly bool, log *slog.Logger) (*worker.Runtime, func(), error) {
	if err := basebandMode(fixtureOnly, config.OnlineConcurrency); err != nil {
		return nil, nil, err
	}
	adaptiveEnabled := os.Getenv("LOCALAGENT_ADAPTIVE_ENABLED") == "1"
	workspaceEnabled := os.Getenv("LOCALAGENT_WORKSPACE_ENABLED") == "1"
	if workspaceEnabled && (fixtureOnly || adaptiveEnabled || os.Getenv("BASEBAND_ENABLED") == "1" ||
		os.Getenv("FEATURE_IMPACT_ENABLED") == "1" || os.Getenv("CI_BUSINESS_QUALITY_ENABLED") == "1" ||
		os.Getenv("LOCALAGENT_CI_SYNTHETIC_ENABLED") == "1" || os.Getenv("LOCALAGENT_LOOP_ENABLED") == "1" ||
		os.Getenv("LOCALAGENT_AGENT_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1") {
		return nil, nil, fmt.Errorf("LOCALAGENT_TARGET_SELECTION_CONFLICT")
	}
	if adaptiveEnabled && (fixtureOnly || os.Getenv("FEATURE_IMPACT_ENABLED") == "1" || os.Getenv("CI_BUSINESS_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_CI_SYNTHETIC_ENABLED") == "1" || os.Getenv("LOCALAGENT_LOOP_ENABLED") == "1" || os.Getenv("LOCALAGENT_AGENT_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1") {
		return nil, nil, fmt.Errorf("LOCALAGENT_TARGET_SELECTION_CONFLICT")
	}
	if os.Getenv("LOCALAGENT_CI_SYNTHETIC_ENABLED") == "1" && (fixtureOnly || config.ExecutionConcurrency == 0) {
		return nil, nil, fmt.Errorf("CI_SYNTHETIC_EXECUTION_MODE_REQUIRED")
	}
	if fixtureOnly && os.Getenv("APP_ENV") != "test" && os.Getenv("APP_ENV") != "development" {
		return nil, nil, fmt.Errorf("CONTROLLED_MODE_PRODUCTION_FORBIDDEN")
	}
	if log == nil {
		log = slog.Default()
	}
	if url == "" {
		return nil, nil, fmt.Errorf("缺少 DATABASE_URL")
	}
	if err := config.Validate(); err != nil {
		return nil, nil, err
	}
	poolConfig, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, nil, fmt.Errorf("非法 DATABASE_URL")
	}
	if err = ConfigurePool(poolConfig, int32(config.ExecutionConcurrency+config.EvaluatorConcurrency+config.OnlineConcurrency+12)); err != nil {
		return nil, nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("数据库连接配置失败")
	}
	k := postgres.Evaluation{Pool: pool, WorkspaceOnly: workspaceEnabled}
	schema := WorkerSchema
	if os.Getenv("BASEBAND_ENABLED") == "1" || os.Getenv("CI_BUSINESS_QUALITY_ENABLED") == "1" || os.Getenv("FEATURE_IMPACT_ENABLED") == "1" {
		schema = cigovernance.Schema
	}
	epoch, err := k.VerifyWorker(ctx, schema)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	var safe bool
	err = pool.QueryRow(ctx, `SELECT NOT (r.rolcreatedb OR r.rolcreaterole OR r.rolbypassrls OR has_schema_privilege(current_user,'public','CREATE') OR has_table_privilege(current_user,'evaluation_results','UPDATE,DELETE,TRUNCATE')) AND has_table_privilege(current_user,'evaluation_results','INSERT') AND has_table_privilege(current_user,'evaluation_attempts','UPDATE') AND has_table_privilege(current_user,'evaluation_evaluator_works','UPDATE') FROM pg_roles r WHERE r.rolname=current_user`).Scan(&safe)
	if err != nil || !safe {
		pool.Close()
		return nil, nil, fmt.Errorf("WORKER_ROLE_PRIVILEGES_REJECTED")
	}
	var target worker.ExecutionTarget = worker.FixtureExecutionTarget{}
	var evaluator worker.Evaluator = worker.FixtureEvaluator{DBTimeout: config.DBTimeout}
	supported := worker.FixtureDefinitionSupported
	closeAdapters := func() {}
	var onlineJudge *provider.LLMJudgeEvaluator
	if os.Getenv("CI_REPLAY_ENABLED") == "1" {
		if workspaceEnabled || fixtureOnly || config.OnlineConcurrency != 0 || os.Getenv("CI_EVIDENCE_APPROVAL_FILE") == "" {
			pool.Close()
			return nil, nil, asset.ErrInvalid
		}
		target = agentquality.ReplayTarget{}
		evaluator = agentquality.DeterministicEvaluator{}
		supported = agentquality.DeterministicSupported
		k.ReplayOnly = true
	} else if os.Getenv("BASEBAND_ENABLED") == "1" {
		c, e := provider.BasebandConfigFromEnv()
		if e != nil {
			pool.Close()
			return nil, nil, e
		}
		t, e := provider.NewBasebandTarget(c, k)
		if e != nil {
			pool.Close()
			return nil, nil, e
		}
		target = t
		evaluator = agentquality.DeterministicEvaluator{}
		supported = func(d metric.EvaluatorDefinition) bool {
			return agentquality.BasebandSupported(d) || agentquality.RepairSupported(d)
		}
		closeAdapters = t.Close
	} else if os.Getenv("FEATURE_IMPACT_ENABLED") == "1" {
		if os.Getenv("LOCALAGENT_CI_SYNTHETIC_ENABLED") == "1" || fixtureOnly || config.OnlineConcurrency != 0 || os.Getenv("CI_BUSINESS_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_LOOP_ENABLED") == "1" || os.Getenv("LOCALAGENT_AGENT_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1" {
			pool.Close()
			return nil, nil, fmt.Errorf("FEATURE_IMPACT_MODE_CONFLICT")
		}
		c, e := provider.FeatureImpactConfigFromEnv()
		if e != nil {
			pool.Close()
			return nil, nil, e
		}
		t, e := provider.NewFeatureImpactTarget(c, k)
		if e != nil {
			pool.Close()
			return nil, nil, e
		}
		target = t
		evaluator = agentquality.DeterministicEvaluator{}
		supported = agentquality.FeatureImpactSupported
		closeAdapters = t.Close
	} else if os.Getenv("CI_BUSINESS_QUALITY_ENABLED") == "1" {
		if os.Getenv("LOCALAGENT_CI_SYNTHETIC_ENABLED") == "1" || fixtureOnly || config.OnlineConcurrency != 0 || os.Getenv("LOCALAGENT_LOOP_ENABLED") == "1" || os.Getenv("LOCALAGENT_AGENT_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1" {
			pool.Close()
			return nil, nil, fmt.Errorf("CI_BUSINESS_MODE_CONFLICT")
		}
		businessConfig, e := provider.BusinessConfigFromEnv()
		if e != nil {
			pool.Close()
			return nil, nil, e
		}
		businessTarget, e := provider.NewCIBusinessTarget(businessConfig, k)
		if e != nil {
			pool.Close()
			return nil, nil, e
		}
		target = businessTarget
		evaluator = agentquality.DeterministicEvaluator{}
		supported = agentquality.CIBusinessSupported
		closeAdapters = businessTarget.Close
	} else if !fixtureOnly {
		var targetConfig provider.LocalAgentConfig
		httpConfig := provider.DefaultHTTPConfig()
		if raw := os.Getenv("JUDGE_HTTP_CONFIG"); raw != "" {
			j, e := asset.ParseJSON([]byte(raw))
			if e != nil || j.Decode(&httpConfig) != nil {
				pool.Close()
				return nil, nil, asset.ErrInvalid
			}
		}
		judge, e := provider.NewLLMJudgeEvaluator(httpConfig, config.DBTimeout, log)
		if e != nil {
			pool.Close()
			return nil, nil, e
		}
		onlineJudge = judge
		var local interface{ Close() }
		if config.ExecutionConcurrency > 0 {
			j, e := asset.ParseJSON([]byte(os.Getenv("LOCALAGENT_TARGET_CONFIG")))
			loopEnabled := os.Getenv("LOCALAGENT_LOOP_ENABLED") == "1"
			qualityEnabled := os.Getenv("LOCALAGENT_AGENT_QUALITY_ENABLED") == "1"
			ciEnabled := os.Getenv("LOCALAGENT_CI_SYNTHETIC_ENABLED") == "1"
			if (ciEnabled && (loopEnabled || qualityEnabled || os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1")) || (loopEnabled && qualityEnabled) || ((loopEnabled || qualityEnabled) && os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1") {
				judge.Close()
				pool.Close()
				return nil, nil, fmt.Errorf("LOCALAGENT_TARGET_SELECTION_CONFLICT")
			}
			if e != nil || (!adaptiveEnabled && !ciEnabled && !loopEnabled && !qualityEnabled && os.Getenv("LOCALAGENT_STAGE13_ENABLED") != "1" && j.Decode(&targetConfig) != nil) {
				judge.Close()
				pool.Close()
				return nil, nil, fmt.Errorf("缺少有效 LOCALAGENT_TARGET_CONFIG")
			}
			if adaptiveEnabled {
				var c provider.AdaptiveConfig
				if j.Decode(&c) != nil {
					judge.Close()
					pool.Close()
					return nil, nil, asset.ErrInvalid
				}
				t, err := provider.NewAdaptiveTarget(c)
				e = err
				local, target = t, t
			} else if ciEnabled {
				var ciTarget *provider.CISyntheticTarget
				ciTarget, e = loadCISyntheticTarget(j, os.Getenv("LOCALAGENT_CI_SYNTHETIC_AUTHORIZATION_PATH"), k)
				local, target = ciTarget, ciTarget
			} else if qualityEnabled {
				var qualityConfig provider.AgentQualityConfig
				if j.Decode(&qualityConfig) != nil {
					judge.Close()
					pool.Close()
					return nil, nil, asset.ErrInvalid
				}
				var qualityTarget *provider.AgentQualityTarget
				qualityTarget, e = provider.NewAgentQualityTarget(qualityConfig, log)
				local, target = qualityTarget, qualityTarget
			} else if loopEnabled {
				var loopConfig provider.AgentLoopConfig
				if j.Decode(&loopConfig) != nil {
					judge.Close()
					pool.Close()
					return nil, nil, asset.ErrInvalid
				}
				var loopTarget *provider.AgentLoopTarget
				loopTarget, e = provider.NewAgentLoopTarget(loopConfig, log)
				local, target = loopTarget, loopTarget
			} else if os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1" {
				var stage13Config provider.Stage13Config
				if j.Decode(&stage13Config) != nil {
					judge.Close()
					pool.Close()
					return nil, nil, asset.ErrInvalid
				}
				var stage13Target *provider.Stage13Target
				stage13Target, e = provider.NewStage13Target(stage13Config)
				if e == nil {
					stage13Target.ReserveExecution = k.ReserveStage13Execution
				}
				local, target = stage13Target, stage13Target
			} else if workspaceEnabled {
				var workspaceTarget *provider.WorkspaceTarget
				workspaceTarget, e = provider.NewWorkspaceTarget(targetConfig)
				local, target = workspaceTarget, workspaceTarget
			} else {
				var legacy *provider.LocalAgentHttpExecutionTarget
				legacy, e = provider.NewLocalAgentHttpExecutionTarget(targetConfig, log)
				local, target = legacy, legacy
			}
			if e != nil {
				judge.Close()
				pool.Close()
				return nil, nil, e
			}
		} else {
			target = nil
		}
		evaluator = qualityEvaluator{Judge: judge}
		supported = func(d metric.EvaluatorDefinition) bool {
			if agentquality.DeterministicSupported(d) {
				return true
			}
			var c provider.JudgeConfig
			return provider.JudgeDefinitionSupported(d) && d.Config.Decode(&c) == nil && c.HTTP == httpConfig
		}
		closeAdapters = func() {
			judge.Close()
			if local != nil {
				local.Close()
			}
		}
	}
	caps, err := k.LoadEvaluatorCapabilities(ctx, supported)
	if err != nil {
		closeAdapters()
		pool.Close()
		return nil, nil, err
	}
	k.Capabilities = caps
	r := &worker.Runtime{Config: config, Backend: k, Target: target, Evaluator: evaluator, Epoch: epoch, Log: log}
	if config.OnlineConcurrency > 0 {
		if onlineJudge == nil {
			onlineJudge, err = provider.NewLLMJudgeEvaluator(provider.DefaultHTTPConfig(), config.DBTimeout, log)
			if err != nil {
				closeAdapters()
				pool.Close()
				return nil, nil, err
			}
			previous := closeAdapters
			closeAdapters = func() { previous(); onlineJudge.Close() }
		}
		store := postgres.Online{Pool: pool}
		r.Online = &worker.OnlineRuntime{Config: config, Store: store, Epoch: epoch, Log: log, Evaluator: provider.OnlineEvaluator{Judge: onlineJudge, Store: store, DBTimeout: config.DBTimeout}}
	}
	return r, func() { closeAdapters(); pool.Close() }, nil
}

// 只从运维指定的本机文件加载，启动时冻结到 Target；不接受 HTTP 参数或热更新。
func loadCISyntheticTarget(config asset.JSON, path string, readers ...evaluation.Reader) (*provider.CISyntheticTarget, error) {
	var c provider.CISyntheticConfig
	var kind map[string]asset.JSON
	_ = config.Decode(&kind)
	_, pair := kind["protocol_version"]
	if (!pair && config.Decode(&c) != nil) || path == "" {
		return nil, asset.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, asset.ErrInvalid
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(raw) > 16384 {
		return nil, asset.ErrInvalid
	}
	j, err := asset.ParseJSON(raw)
	if pair {
		var pairConfig provider.CIPairConfig
		var authorization provider.CIPairAuthorization
		if err != nil || config.Decode(&pairConfig) != nil || j.Decode(&authorization) != nil {
			return nil, asset.ErrInvalid
		}
		if len(readers) != 1 {
			return nil, asset.ErrInvalid
		}
		return provider.NewCIPairTarget(pairConfig, authorization, readers[0])
	}
	var a provider.CISyntheticAttemptAuthorization
	if err != nil || j.Decode(&a) != nil {
		return nil, asset.ErrInvalid
	}
	return provider.NewCISyntheticTarget(c, a)
}

type qualityEvaluator struct{ Judge *provider.LLMJudgeEvaluator }

func (q qualityEvaluator) Evaluate(ctx context.Context, in worker.EvaluationInput) (worker.EvaluationOutput, error) {
	if in.Work.Metadata.Spec.Definition.Kind == metric.LLMJudge {
		return q.Judge.Evaluate(ctx, in)
	}
	return (agentquality.DeterministicEvaluator{}).Evaluate(ctx, in)
}
