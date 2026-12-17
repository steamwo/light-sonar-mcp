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
	moreAvailable := false
	seen := map[string]int{}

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
		if res.Matched > limit {
			moreAvailable = true
		}
		for _, finding := range res.Findings {
			// Each query applies one kind's policy. Keep only that kind so a
			// different impact cannot bypass its own risk threshold.
			finding.Kinds = []model.FindingKind{kind}
			if index, ok := seen[finding.Key]; ok {
				mergeFinding(&all[index], finding)
				continue
			}
			seen[finding.Key] = len(all)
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
		if res.Matched > limit {
			moreAvailable = true
		}
		for _, finding := range res.Findings {
			if index, ok := seen[finding.Key]; ok {
				mergeFinding(&all[index], finding)
				continue
			}
			seen[finding.Key] = len(all)
			all = append(all, finding)
		}
	}

	sonar.SortFindings(all)
	if len(all) > limit {
		moreAvailable = true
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
			Matched: matched, Returned: len(all), MoreAvailable: moreAvailable, ByKind: byKind,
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
		}
		return model.FindingDetail{Finding: issue.Finding, Rule: rule.Rule, Guidance: rule.Guidance, Flows: issue.Flows}, nil
	}

	hotspot, err := client.GetHotspot(ctx, cfg.ProjectKey, key)
	if err != nil {
		return model.FindingDetail{}, mapSonarError(err, true)
	}
	if hotspot == nil {
		return model.FindingDetail{}, apperr.New(apperr.CodeFindingNotFound, "finding was not found in the current SonarQube project")
	}
	return *hotspot, nil
}

func (s *Service) UpdateFindingStatus(ctx context.Context, workspace, key string, action model.FindingAction, comment string) (model.FindingStatusUpdate, error) {
	if strings.TrimSpace(key) == "" {
		return model.FindingStatusUpdate{}, apperr.New(apperr.CodeInvalidArgument, "finding key is required")
	}
	if strings.TrimSpace(string(action)) == "" {
		return model.FindingStatusUpdate{}, apperr.New(apperr.CodeInvalidArgument, "action is required")
	}

	git, err := gitctx.Discover(workspace)
	if err != nil {
		return model.FindingStatusUpdate{}, err
	}
	cfg, err := config.Discover(git.Root)
	if err != nil {
		return model.FindingStatusUpdate{}, err
	}
	client := sonar.NewClient(cfg.HostURL, cfg.Token)
	version, err := client.ServerVersion(ctx)
	if err != nil {
		return model.FindingStatusUpdate{}, mapSonarError(err, false)
	}
	if err := checkVersion(version); err != nil {
		return model.FindingStatusUpdate{}, err
	}

	issue, err := client.GetIssue(ctx, cfg.ProjectKey, key)
	if err != nil {
		return model.FindingStatusUpdate{}, mapSonarError(err, false)
	}
	if issue != nil {
		transition := ""
		switch action {
		case model.ActionFalsePositive:
			transition = "falsepositive"
		case model.ActionAccept:
			transition = "accept"
		case model.ActionReopen:
			transition = "reopen"
		default:
			return model.FindingStatusUpdate{}, apperr.New(apperr.CodeInvalidArgument, "normal issues only support actions: false_positive, accept, reopen")
		}
		if strings.TrimSpace(comment) != "" {
			return model.FindingStatusUpdate{}, apperr.New(apperr.CodeInvalidArgument, "comment is only supported for Security Hotspot status changes")
		}
		if err := client.TransitionIssue(ctx, key, transition); err != nil {
			return model.FindingStatusUpdate{}, mapSonarError(err, false)
		}
		updated, err := client.GetIssue(ctx, cfg.ProjectKey, key)
		if err != nil {
			return model.FindingStatusUpdate{}, mapSonarError(err, false)
		}
		result := model.FindingStatusUpdate{Key: key, Kind: firstIssueKind(issue.Finding), Action: action}
		if updated != nil {
			result.Kind = firstIssueKind(updated.Finding)
			result.Status = updated.Finding.Status
			result.Resolution = updated.Finding.Resolution
		}
		return result, nil
	}

	hotspot, err := client.GetHotspot(ctx, cfg.ProjectKey, key)
	if err != nil {
		return model.FindingStatusUpdate{}, mapSonarError(err, true)
	}
	if hotspot == nil {
		return model.FindingStatusUpdate{}, apperr.New(apperr.CodeFindingNotFound, "finding was not found in the current SonarQube project")
	}

	status, resolution := "", ""
	switch action {
	case model.ActionSafe:
		status, resolution = "REVIEWED", "SAFE"
	case model.ActionFixed:
		status, resolution = "REVIEWED", "FIXED"
	case model.ActionAcknowledged:
		status, resolution = "REVIEWED", "ACKNOWLEDGED"
	case model.ActionReopen:
		status = "TO_REVIEW"
	default:
		return model.FindingStatusUpdate{}, apperr.New(apperr.CodeInvalidArgument, "Security Hotspots only support actions: safe, fixed, acknowledged, reopen")
	}
	if err := client.ChangeHotspotStatus(ctx, key, status, resolution, comment); err != nil {
		return model.FindingStatusUpdate{}, mapSonarError(err, false)
	}
	updated, err := client.GetHotspot(ctx, cfg.ProjectKey, key)
	if err != nil {
		return model.FindingStatusUpdate{}, mapSonarError(err, true)
	}
	result := model.FindingStatusUpdate{Key: key, Kind: model.KindHotspot, Action: action, Status: status, Resolution: resolution}
	if updated != nil {
		result.Status = updated.Finding.Status
		result.Resolution = updated.Finding.Resolution
	}
	return result, nil
}

func mergeFinding(existing *model.Finding, incoming model.Finding) {
	for _, kind := range incoming.Kinds {
		if !containsKind(existing.Kinds, kind) {
			existing.Kinds = append(existing.Kinds, kind)
		}
	}
	if riskSeverityRank(incoming.Risk) > riskSeverityRank(existing.Risk) {
		existing.Risk = incoming.Risk
		existing.RiskSource = incoming.RiskSource
	}
}

func riskSeverityRank(risk model.Risk) int {
	switch risk {
	case model.RiskBlocker:
		return 5
	case model.RiskHigh:
		return 4
	case model.RiskMedium:
		return 3
	case model.RiskLow:
		return 2
	case model.RiskInfo:
		return 1
	default:
		return 0
	}
}

func firstIssueKind(f model.Finding) model.FindingKind {
	for _, kind := range f.Kinds {
		if kind == model.KindVulnerability {
			return kind
		}
	}
	for _, kind := range f.Kinds {
		if kind == model.KindBug {
			return kind
		}
	}
	return ""
}

func (s *Service) resolve(ctx context.Context, workspace string, scope model.Scope) (resolved, error) {
	if !validScope(scope) {
		return resolved{}, apperr.New(apperr.CodeInvalidArgument, "scope must be one of: auto, current, latest")
	}
	git, err := gitctx.Discover(workspace)
	if err != nil {
		return resolved{}, err
	}
	cfg, err := config.Discover(git.Root)
	if err != nil {
		return resolved{}, err
	}
	client := sonar.NewClient(cfg.HostURL, cfg.Token)
	version, err := client.ServerVersion(ctx)
	if err != nil {
		return resolved{}, mapSonarError(err, false)
	}
	if err := checkVersion(version); err != nil {
		return resolved{}, err
	}
	branches, err := client.ListBranches(ctx, cfg.ProjectKey)
	if err != nil {
		return resolved{}, mapSonarError(err, true)
	}
	selected, err := resolveScope(scope, git, branches)
	if err != nil {
		return resolved{}, err
	}

	mctx := model.Context{
		Server:        model.ServerContext{URL: cfg.HostURL, Version: version},
		Project:       model.ProjectContext{Key: cfg.ProjectKey, KeySource: cfg.ProjectKeySource},
		Workspace:     model.WorkspaceContext{Root: git.Root, GitBranch: git.Branch, DetachedHead: git.DetachedHead},
		Scope:         selected,
		Configuration: model.ConfigurationContext{HostSource: cfg.HostSource, TokenSource: cfg.TokenSource, Authenticated: cfg.Token != ""},
	}
	return resolved{Git: git, Config: cfg, Client: client, Ctx: mctx}, nil
}

func resolveScope(requested model.Scope, git gitctx.Context, branches []model.Branch) (model.ScopeContext, error) {
	analyzed := make([]model.Branch, 0, len(branches))
	for _, b := range branches {
		if strings.TrimSpace(b.AnalysisDate) != "" {
			analyzed = append(analyzed, b)
		}
	}
	if len(analyzed) == 0 {
		return model.ScopeContext{}, apperr.New(apperr.CodeNoAnalyzedBranch, "the SonarQube project has no analyzed branch")
	}

	findCurrent := func() (model.Branch, bool) {
		if git.DetachedHead || git.Branch == "" {
			return model.Branch{}, false
		}
		for _, b := range analyzed {
			if b.Name == git.Branch {
				return b, true
			}
		}
		return model.Branch{}, false
	}
	latest := func() model.Branch {
		copyBranches := append([]model.Branch(nil), analyzed...)
		sort.SliceStable(copyBranches, func(i, j int) bool {
			return copyBranches[i].ParsedAnalysisDate().After(copyBranches[j].ParsedAnalysisDate())
		})
		return copyBranches[0]
	}
	toCtx := func(b model.Branch, selected model.Scope, fallback bool, reason string) model.ScopeContext {
		return model.ScopeContext{
			Requested: requested, Selected: selected, SonarBranch: b.Name, SonarBranchIsMain: b.IsMain,
			AnalysisDate: b.AnalysisDate, Fallback: fallback, Reason: reason,
		}
	}

	switch requested {
	case model.ScopeCurrent:
		if git.DetachedHead || git.Branch == "" {
			return model.ScopeContext{}, apperr.WithHint(
				apperr.New(apperr.CodeGitBranchNotFound, "current Git checkout is detached and has no branch name"),
				"Use scope='latest' or scope='auto'.",
			)
		}
		if b, ok := findCurrent(); ok {
			return toCtx(b, model.ScopeCurrent, false, ""), nil
		}
		return model.ScopeContext{}, apperr.WithHint(
			apperr.New(apperr.CodeCurrentBranchNotAnalyzed, fmt.Sprintf("Git branch %q has no SonarQube analysis", git.Branch)),
			"Use scope='auto' or scope='latest'.",
		)
	case model.ScopeLatest:
		return toCtx(latest(), model.ScopeLatest, false, ""), nil
	case model.ScopeAuto:
		if b, ok := findCurrent(); ok {
			return toCtx(b, model.ScopeCurrent, false, ""), nil
		}
		reason := "Current Git branch has no SonarQube analysis"
		if git.DetachedHead || git.Branch == "" {
			reason = "Current Git checkout is detached; using the latest analyzed SonarQube branch"
		}
		return toCtx(latest(), model.ScopeLatest, true, reason), nil
	default:
		return model.ScopeContext{}, apperr.New(apperr.CodeInvalidArgument, "invalid scope")
	}
}

func validateFindingsInput(scope model.Scope, kinds []model.FindingKind, risk model.RiskFilter, riskByKind map[model.FindingKind]model.RiskFilter, limit int) error {
	if !validScope(scope) {
		return apperr.New(apperr.CodeInvalidArgument, "scope must be one of: auto, current, latest")
	}
	if len(kinds) == 0 {
		return apperr.New(apperr.CodeInvalidArgument, "at least one finding kind is required")
	}
	for _, k := range kinds {
		if k != model.KindBug && k != model.KindVulnerability && k != model.KindHotspot {
			return apperr.New(apperr.CodeInvalidArgument, "kinds may only contain BUG, VULNERABILITY, HOTSPOT")
		}
	}
	if risk != model.RiskFilterDefault && risk != model.RiskFilterHigh && risk != model.RiskFilterAll {
		return apperr.New(apperr.CodeInvalidArgument, "risk must be default, high, or all")
	}
	for kind, kindRisk := range riskByKind {
		if kind != model.KindBug && kind != model.KindVulnerability && kind != model.KindHotspot {
			return apperr.New(apperr.CodeInvalidArgument, "riskByKind may only contain BUG, VULNERABILITY, HOTSPOT")
		}
		if kindRisk != model.RiskFilterHigh && kindRisk != model.RiskFilterAll {
			return apperr.New(apperr.CodeInvalidArgument, "riskByKind values must be high or all")
		}
	}
	if limit < 1 || limit > 500 {
		return apperr.New(apperr.CodeInvalidArgument, "limit must be between 1 and 500")
	}
	return nil
}

func effectiveRisk(kind model.FindingKind, risk model.RiskFilter, riskByKind map[model.FindingKind]model.RiskFilter) model.RiskFilter {
	if kindRisk, ok := riskByKind[kind]; ok {
		return kindRisk
	}
	if risk == model.RiskFilterHigh || risk == model.RiskFilterAll {
		return risk
	}
	if kind == model.KindBug {
		return model.RiskFilterHigh
	}
	return model.RiskFilterAll
}

func validScope(scope model.Scope) bool {
	return scope == model.ScopeAuto || scope == model.ScopeCurrent || scope == model.ScopeLatest
}

func containsKind(kinds []model.FindingKind, want model.FindingKind) bool {
	for _, k := range kinds {
		if k == want {
			return true
		}
	}
	return false
}

func checkVersion(version string) error {
	parts := strings.FieldsFunc(version, func(r rune) bool { return r == '.' || r == '-' || r == ' ' || r == '(' || r == ')' })
	if len(parts) < 2 {
		return nil // Do not reject an unknown future version format.
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return nil
	}
	if major < 10 || (major == 10 && minor < 7) {
		return apperr.New(apperr.CodeUnsupportedSonarVersion, fmt.Sprintf("SonarQube %s is older than the supported baseline 10.7", version))
	}
	return nil
}

func mapSonarError(err error, projectLookup bool) error {
	var apiErr *sonar.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusUnauthorized:
			return apperr.New(apperr.CodeSonarUnauthorized, "SonarQube rejected the configured token")
		case http.StatusForbidden:
			if projectLookup {
				return apperr.New(apperr.CodeProjectNotFoundForbidden, "SonarQube project was not found or the token lacks Browse permission")
			}
			return apperr.New(apperr.CodeSonarUnauthorized, "the token lacks permission for this SonarQube resource")
		case http.StatusNotFound:
			if projectLookup {
				return apperr.New(apperr.CodeProjectNotFoundForbidden, "SonarQube project was not found or is not visible to the configured token")
			}
		}
		return apperr.New(apperr.CodeSonarAPIError, fmt.Sprintf("SonarQube API request failed with HTTP %d", apiErr.StatusCode))
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return apperr.Wrap(apperr.CodeSonarUnavailable, "cannot reach SonarQube", err)
	}
	return apperr.Wrap(apperr.CodeSonarAPIError, "SonarQube API request failed", err)
}
