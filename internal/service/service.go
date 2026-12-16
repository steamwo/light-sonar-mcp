package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/steamwo/light-sonar-mcp/internal/apperr"
	"github.com/steamwo/light-sonar-mcp/internal/config"
	"github.com/steamwo/light-sonar-mcp/internal/gitctx"
	"github.com/steamwo/light-sonar-mcp/internal/model"
	"github.com/steamwo/light-sonar-mcp/internal/sonar"
)

type Service struct{}

func New() *Service { return &Service{} }

type resolved struct {
	Git    gitctx.Context
	Config config.Config
	Client *sonar.Client
	Ctx    model.Context
}

func (s *Service) Context(ctx context.Context, workspace string, scope model.Scope) (model.Context, error) {
	r, err := s.resolve(ctx, workspace, scope)
	if err != nil {
		return model.Context{}, err
	}
	return r.Ctx, nil
}

func (s *Service) Findings(ctx context.Context, workspace string, scope model.Scope, kinds []model.FindingKind, risk model.RiskFilter, riskByKind map[model.FindingKind]model.RiskFilter, limit int) (model.FindingsResult, error) {
	if err := validateFindingsInput(scope, kinds, risk, riskByKind, limit); err != nil {
		return model.FindingsResult{}, err
	}
	r, err := s.resolve(ctx, workspace, scope)
	if err != nil {
		return model.FindingsResult{}, err
	}

	all := make([]model.Finding, 0, limit*2)
	matched := 0
	seen := map[string]bool{}

	for _, kind := range []model.FindingKind{model.KindBug, model.KindVulnerability} {
		if !containsKind(kinds, kind) {
			continue
		}
		kindRisk := effectiveRisk(kind, risk, riskByKind)
		res, err := r.Client.SearchIssues(ctx, sonar.IssueSearchOptions{
			ProjectKey: r.Config.ProjectKey,
			Branch:     r.Ctx.Scope.SonarBranch,
			BranchMain: r.Ctx.Scope.SonarBranchIsMain,
			Kinds:      []model.FindingKind{kind}, Risk: kindRisk, Limit: limit,
		})
		if err != nil {
			return model.FindingsResult{}, mapSonarError(err, false)
		}
		matched += res.Matched
		for _, finding := range res.Findings {
			if seen[finding.Key] {
				continue
			}
			seen[finding.Key] = true
			all = append(all, finding)
		}
	}

	if containsKind(kinds, model.KindHotspot) {
		kindRisk := effectiveRisk(model.KindHotspot, risk, riskByKind)
		res, err := r.Client.SearchHotspots(ctx, sonar.HotspotSearchOptions{
			ProjectKey: r.Config.ProjectKey,
			Branch:     r.Ctx.Scope.SonarBranch,
			BranchMain: r.Ctx.Scope.SonarBranchIsMain,
			Risk:       kindRisk, Limit: limit,
		})
		if err != nil {
			return model.FindingsResult{}, mapSonarError(err, false)
		}
		matched += res.Matched
		for _, finding := range res.Findings {
			if seen[finding.Key] {
				continue
			}
			seen[finding.Key] = true
			all = append(all, finding)
		}
	}

	sonar.SortFindings(all)
	if len(all) > limit {
		all = all[:limit]
	}
	byKind := map[model.FindingKind]int{
		model.KindBug: 0, model.KindVulnerability: 0, model.KindHotspot: 0,
	}
	for _, f := range all {
		for _, k := range f.Kinds {
			if containsKind(kinds, k) {
				byKind[k]++
			}
		}
	}
	return model.FindingsResult{
		Context: model.FindingsContext{
			ProjectKey: r.Config.ProjectKey, GitBranch: r.Git.Branch,
			SonarBranch: r.Ctx.Scope.SonarBranch, AnalysisDate: r.Ctx.Scope.AnalysisDate,
			Fallback: r.Ctx.Scope.Fallback,
		},
		Summary: model.FindingsSummary{
			Matched: matched, Returned: len(all), MoreAvailable: matched > len(all), ByKind: byKind,
		},
		Findings: all,
	}, nil
}

func (s *Service) Finding(ctx context.Context, workspace, key string) (model.FindingDetail, error) {
	if strings.TrimSpace(key) == "" {
		return model.FindingDetail{}, apperr.New(apperr.CodeInvalidArgument, "finding key is required")
	}
	git, err := gitctx.Discover(workspace)
	if err != nil {
		return model.FindingDetail{}, err
	}
	cfg, err := config.Discover(git.Root)
	if err != nil {
		return model.FindingDetail{}, err
	}
	client := sonar.NewClient(cfg.HostURL, cfg.Token)
	version, err := client.ServerVersion(ctx)
	if err != nil {
		return model.FindingDetail{}, mapSonarError(err, false)
	}
	if err := checkVersion(version); err != nil {
		return model.FindingDetail{}, err
	}

	issue, err := client.GetIssue(ctx, cfg.ProjectKey, key)
	if err != nil {
		return model.FindingDetail{}, mapSonarError(err, false)
	}
	if issue != nil {
		rule, err := client.GetRule(ctx, issue.Finding.RuleKey, issue.RuleDescriptionContext)
		if err != nil {
			return model.FindingDetail{}, mapSonarError(err, false)