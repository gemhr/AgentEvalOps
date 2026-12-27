package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"agentevalops/go-backend/internal/agentquality"
	"agentevalops/go-backend/internal/asset"
	"agentevalops/go-backend/internal/evaluation"
	"agentevalops/go-backend/internal/httpapi"
	"agentevalops/go-backend/internal/identity"
	"agentevalops/go-backend/internal/metric"
	"agentevalops/go-backend/internal/postgres"
	"agentevalops/go-backend/internal/provider"
	"agentevalops/go-backend/internal/worker"
	"github.com/jackc/pgx/v5/pgxpool"
)

func API(ctx context.Context, config httpapi.Config, controlledDev, fixtureOnly bool, log *slog.Logger) (*httpapi.Server, func(), error) {
	if err := basebandMode(fixtureOnly, 0); err != nil {
		return nil, nil, err
	}
	environment := os.Getenv("APP_ENV")
	if log == nil {
		log = slog.Default()
	}
	if os.Getenv("DATABASE_URL") == "" || len(os.Getenv("PRODUCT_API_PEPPER")) < 32 {
		return nil, nil, fmt.Errorf("API_SECRET_CONFIG_REJECTED")
	}
	if (controlledDev || fixtureOnly) && environment != "test" && environment != "development" {
		return nil, nil, fmt.Errorf("CONTROLLED_MODE_PRODUCTION_FORBIDDEN")
	}
	c, err := pgxpool.ParseConfig(os.Getenv("DATABASE_URL"))
	if err != nil {
		return nil, nil, fmt.Errorf("DATABASE_CONFIG_REJECTED")
	}
	if err = ConfigurePool(c, 24); err != nil {
		return nil, nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, c)
	if err != nil {
		return nil, nil, fmt.Errorf("DATABASE_CONFIG_REJECTED")
	}
	closeDB := func() { pool.Close() }
	ident := postgres.ProductIdentity{Pool: pool, Pepper: []byte(os.Getenv("PRODUCT_API_PEPPER"))}
	epoch, err := ident.VerifyAPI(ctx)
	if err != nil {
		closeDB()
		return nil, nil, err
	}
	k := postgres.Evaluation{Pool: pool}
	httpConfig := provider.DefaultHTTPConfig()
	if raw := os.Getenv("JUDGE_HTTP_CONFIG"); raw != "" && os.Getenv("CI_BUSINESS_QUALITY_ENABLED") != "1" {
		j, e := asset.ParseJSON([]byte(raw))
		if e != nil || j.Decode(&httpConfig) != nil {
			closeDB()
			return nil, nil, asset.ErrInvalid
		}
	}
	supported := func(d metric.EvaluatorDefinition) bool {
		if agentquality.DeterministicSupported(d) {
			return true
		}
		var c provider.JudgeConfig
		return provider.JudgeDefinitionSupported(d) && d.Config.Decode(&c) == nil && c.HTTP == httpConfig
	}
	if fixtureOnly {
		supported = worker.FixtureDefinitionSupported
	}
	var businessTarget *evaluation.Target
	var featureTarget *evaluation.Target
	var basebandTarget *evaluation.Target
	if os.Getenv("BASEBAND_ENABLED") == "1" {
		c, e := provider.BasebandConfigFromEnv()
		if e != nil {
			closeDB()
			return nil, nil, e
		}
		frozen, _ := asset.Freeze(c)
		capabilities, _ := asset.Freeze(map[string]any{"mode": "SEALED_RUN_REPLAY", "input_contract": agentquality.BasebandInput})
		basebandTarget = &evaluation.Target{ID: provider.BasebandTargetID, Kind: provider.BasebandTargetKind, Version: provider.BasebandTargetVersion, Config: frozen, Capabilities: capabilities, TimeoutMilliseconds: c.CallMilliseconds}
		supported = func(d metric.EvaluatorDefinition) bool {
			return agentquality.BasebandSupported(d) || agentquality.RepairSupported(d)
		}
	}
	if os.Getenv("FEATURE_IMPACT_ENABLED") == "1" {
		if fixtureOnly || os.Getenv("CI_BUSINESS_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_LOOP_ENABLED") == "1" || os.Getenv("LOCALAGENT_AGENT_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1" {
			closeDB()
			return nil, nil, fmt.Errorf("FEATURE_IMPACT_MODE_CONFLICT")
		}
		c, e := provider.FeatureImpactConfigFromEnv()
		if e != nil {
			closeDB()
			return nil, nil, e
		}
		frozen, _ := asset.Freeze(c)
		capabilities, _ := asset.Freeze(map[string]any{"mode": "FROZEN_PUBLIC_INPUT"})
		featureTarget = &evaluation.Target{ID: provider.FeatureImpactTargetID, Kind: provider.FeatureImpactTargetKind, Version: provider.FeatureImpactTargetVersion, Config: frozen, Capabilities: capabilities, TimeoutMilliseconds: c.CallMilliseconds}
		supported = agentquality.FeatureImpactSupported
	}
	if os.Getenv("CI_BUSINESS_QUALITY_ENABLED") == "1" {
		if fixtureOnly || os.Getenv("LOCALAGENT_LOOP_ENABLED") == "1" || os.Getenv("LOCALAGENT_AGENT_QUALITY_ENABLED") == "1" || os.Getenv("LOCALAGENT_STAGE13_ENABLED") == "1" {
			closeDB()
			return nil, nil, fmt.Errorf("CI_BUSINESS_MODE_CONFLICT")
		}
		businessConfig, e := provider.BusinessConfigFromEnv()
		if e != nil {
			closeDB()
			return nil, nil, e
		}
		frozen, _ := asset.Freeze(businessConfig)
		capabilities, _ := asset.Freeze(map[string]any{"mode": "STATELESS_BUSINESS_REPLAY"})
		businessTarget = &evaluation.Target{ID: provider.CIBusinessTargetID, Kind: provider.CIBusinessTargetKind, Version: provider.CIBusinessTargetVersion, Config: frozen, Capabilities: capabilities, TimeoutMilliseconds: businessConfig.Transport.CallMilliseconds}
		supported = agentquality.CIBusinessSupported
	}
	k.Capabilities, err = k.LoadEvaluatorCapabilities(ctx, supported)
	if err != nil {
		closeDB()
		return nil, nil, fmt.Errorf("CAPABILITY_CONFIG_REJECTED")
	}
	s := httpapi.Server{Pool: pool, Identity: ident, Config: config, Epoch: epoch, Kernel: k, SupportsEvaluator: supported, CIBusinessTarget: businessTarget, FeatureImpactTarget: featureTarget, BasebandTarget: basebandTarget, Log: log}
	s.WorkspaceKey = []byte(os.Getenv("PRODUCT_WORKSPACE_SIGNING_KEY"))
	if controlledDev {
		s.Dev = &identity.DevAuth{Environment: environment, PrincipalID: os.Getenv("PRODUCT_DEV_PRINCIPAL_ID"), OrganizationID: os.Getenv("PRODUCT_DEV_ORGANIZATION_ID"), Password: os.Getenv("PRODUCT_DEV_PASSWORD"), SigningKey: []byte(os.Getenv("PRODUCT_DEV_SIGNING_KEY")), Lifetime: 15 * time.Minute}
		log.Warn("CONTROLLED_DEV_AUTH", "environment", environment)
	}
	api, err := httpapi.New(s)
	if err != nil {
		closeDB()
		return nil, nil, fmt.Errorf("API_CONFIG_REJECTED")
	}
	return api, closeDB, nil
}
