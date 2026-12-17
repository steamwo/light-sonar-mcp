package sonar

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/steamwo/light-sonar-mcp/internal/model"
)

const maxPageSize = 500

type APIError struct {
	StatusCode int
	Path       string
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("SonarQube API %s returned HTTP %d", e.Path, e.StatusCode)
}

type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

func NewClient(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 20 * time.Second},
	}
}

func (c *Client) ServerVersion(ctx context.Context) (string, error) {
	body, err := c.get(ctx, "/api/server/version", nil)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

func (c *Client) ListBranches(ctx context.Context, projectKey string) ([]model.Branch, error) {
	q := url.Values{"project": {projectKey}}
	var resp struct {
		Branches []struct {
			Name         string `json:"name"`
			IsMain       bool   `json:"isMain"`
			AnalysisDate string `json:"analysisDate"`
		} `json:"branches"`
	}
	if err := c.getJSON(ctx, "/api/project_branches/list", q, &resp); err != nil {
		return nil, err
	}
	out := make([]model.Branch, 0, len(resp.Branches))
	for _, b := range resp.Branches {
		out = append(out, model.Branch{Name: b.Name, IsMain: b.IsMain, AnalysisDate: b.AnalysisDate})
	}
	return out, nil
}

type IssueSearchOptions struct {
	ProjectKey string
	Branch     string
	BranchMain bool
	Kinds      []model.FindingKind
	Risk       model.RiskFilter
	Limit      int
}

type SearchResult struct {
	Findings []model.Finding
	Matched  int
}

func (c *Client) SearchIssues(ctx context.Context, opt IssueSearchOptions) (SearchResult, error) {
	qualities := make([]string, 0, 2)
	if containsKind(opt.Kinds, model.KindBug) {
		qualities = append(qualities, "RELIABILITY")
	}
	if containsKind(opt.Kinds, model.KindVulnerability) {
		qualities = append(qualities, "SECURITY")
	}
	if len(qualities) == 0 || opt.Limit <= 0 {
		return SearchResult{}, nil
	}

	q := url.Values{}
	q.Set("components", opt.ProjectKey)
	q.Set("resolved", "false")
	q.Set("impactSoftwareQualities", strings.Join(qualities, ","))
	if opt.Risk == model.RiskFilterHigh {
		q.Set("impactSeverities", "HIGH,BLOCKER")
	}
	if opt.Branch != "" && !opt.BranchMain {
		q.Set("branch", opt.Branch)
	}
	q.Set("p", "1")
	q.Set("ps", strconv.Itoa(min(opt.Limit, maxPageSize)))

	var resp issuesResponse
	if err := c.getJSON(ctx, "/api/issues/search", q, &resp); err != nil {
		return SearchResult{}, err
	}
	paths := componentPaths(resp.Components)
	findings := make([]model.Finding, 0, min(opt.Limit, len(resp.Issues)))
	for _, issue := range resp.Issues {
		f := normalizeIssue(issue, paths)
		requestedRisks := requestedIssueRisks(f, opt.Kinds)
		acceptedKinds := make([]model.FindingKind, 0, len(requestedRisks))
		bestRisk := model.Risk("")
		for _, kind := range opt.Kinds {
			kindRisk, ok := requestedRisks[kind]
			if !ok {
				continue
			}
			if opt.Risk == model.RiskFilterHigh && kindRisk != model.RiskHigh && kindRisk != model.RiskBlocker {
				continue
			}
			if !containsKind(acceptedKinds, kind) {
				acceptedKinds = append(acceptedKinds, kind)
			}
			if riskRank(kindRisk) > riskRank(bestRisk) {
				bestRisk = kindRisk
			}
		}
		if len(acceptedKinds) == 0 {
			continue
		}
		f.Kinds = acceptedKinds
		f.Risk = bestRisk
		findings = append(findings, f)
		if len(findings) == opt.Limit {
			break
		}
	}
	return SearchResult{Findings: findings, Matched: resp.Paging.Total}, nil
}

type HotspotSearchOptions struct {
	ProjectKey string
	Branch     string
	BranchMain bool
	Risk       model.RiskFilter
	Limit      int
}

func (c *Client) SearchHotspots(ctx context.Context, opt HotspotSearchOptions) (SearchResult, error) {
	if opt.Limit <= 0 {
		return SearchResult{}, nil
	}
	queries := []url.Values{
		{"project": {opt.ProjectKey}, "status": {"TO_REVIEW"}},
		{"project": {opt.ProjectKey}, "status": {"REVIEWED"}, "resolution": {"ACKNOWLEDGED"}},
	}
	if opt.Branch != "" && !opt.BranchMain {
		for _, q := range queries {
			q.Set("branch", opt.Branch)
		}
	}

	matched := 0
	findings := make([]model.Finding, 0, opt.Limit)
	seen := map[string]bool{}
	for _, base := range queries {
		for page := 1; ; page++ {
			q := cloneValues(base)
			q.Set("p", strconv.Itoa(page))
			q.Set("ps", strconv.Itoa(maxPageSize))
			var resp hotspotsSearchResponse
			if err := c.getJSON(ctx, "/api/hotspots/search", q, &resp); err != nil {
				return SearchResult{}, err
			}
			paths := componentPaths(resp.Components)
			for _, hs := range resp.Hotspots {
				if seen[hs.Key] {
					continue
				}
				seen[hs.Key] = true
				if opt.Risk == model.RiskFilterHigh && strings.ToUpper(hs.VulnerabilityProbability) != string(model.RiskHigh) {
					continue
				}
				matched++
				if len(findings) < opt.Limit {
					findings = append(findings, normalizeHotspot(hs, paths))
				}
			}
			if page*resp.Paging.PageSize >= resp.Paging.Total || len(resp.Hotspots) == 0 {
				break
			}
		}
	}
	return SearchResult{Findings: findings, Matched: matched}, nil
}

type IssueDetail struct {
	Finding                model.Finding
	Flows                  []model.Flow
	RuleDescriptionContext string
}

func (c *Client) GetIssue(ctx context.Context, projectKey, key string) (*IssueDetail, error) {
	q := url.Values{"issues": {key}, "p": {"1"}, "ps": {"1"}}
	var resp issuesResponse
	if err := c.getJSON(ctx, "/api/issues/search", q, &resp); err != nil {
		return nil, err
	}
	if len(resp.Issues) == 0 {
		return nil, nil
	}
	issue := resp.Issues[0]
	if issue.Project != projectKey {
		return nil, nil
	}
	paths := componentPaths(resp.Components)
	f := normalizeIssue(issue, paths)
	return &IssueDetail{
		Finding:                f,
		Flows:                  normalizeFlows(issue.Flows, paths, issue.Component),
		RuleDescriptionContext: issue.RuleDescriptionContextKey,
	}, nil
}

type RuleDetail struct {
	Rule     model.Rule
	Guidance model.Guidance
}

func (c *Client) GetRule(ctx context.Context, ruleKey, contextKey string) (RuleDetail, error) {
	q := url.Values{"key": {ruleKey}, "actives": {"false"}}
	var resp ruleShowResponse
	if err := c.getJSON(ctx, "/api/rules/show", q, &resp); err != nil {
		return RuleDetail{}, err
	}
	impacts := make([]model.Impact, 0, len(resp.Rule.Impacts))
	for _, impact := range resp.Rule.Impacts {
		impacts = append(impacts, model.Impact{Quality: impact.SoftwareQuality, Severity: model.Risk(strings.ToUpper(impact.Severity))})
	}
	guidance := model.Guidance{Format: "html", ContextKey: contextKey}
	guidance.RootCause = selectSection(resp.Rule.DescriptionSections, "root_cause", contextKey)
	if guidance.RootCause == "" {
		guidance.RootCause = resp.Rule.HTMLDesc
	}
	guidance.HowToFix = selectSection(resp.Rule.DescriptionSections, "how_to_fix", contextKey)
	return RuleDetail{
		Rule: model.Rule{
			Key: resp.Rule.Key, Name: resp.Rule.Name, Impacts: impacts,
			Tags: resp.Rule.Tags, SysTags: resp.Rule.SysTags,
		},
		Guidance: guidance,
	}, nil
}

func (c *Client) GetHotspot(ctx context.Context, projectKey, key string) (*model.FindingDetail, error) {
	q := url.Values{"hotspot": {key}}
	var resp hotspotShowResponse
	if err := c.getJSON(ctx, "/api/hotspots/show", q, &resp); err != nil {
		if apiErr, ok := err.(*APIError); ok && apiErr.StatusCode == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	if resp.Project.Key != projectKey {
		return nil, nil
	}
	file := resp.Component.Path
	if file == "" {
		file = resp.Component.LongName
	}
	finding := model.Finding{
		Key: resp.Key, Kinds: []model.FindingKind{model.KindHotspot},
		Risk: model.Risk(strings.ToUpper(resp.Rule.VulnerabilityProbability)), RiskSource: "vulnerabilityProbability",
		RuleKey: resp.Rule.Key, Message: resp.Message, File: file, Line: resp.Line,
		TextRange: normalizeTextRange(resp.TextRange), Status: resp.Status, Resolution: resp.Resolution,
		CreationDate: resp.CreationDate, UpdateDate: resp.UpdateDate,
	}
	paths := map[string]string{resp.Component.Key: file}
	return &model.FindingDetail{
		Finding: finding,
		Rule:    model.Rule{Key: resp.Rule.Key, Name: resp.Rule.Name},
		Guidance: model.Guidance{
			Format: "html", RootCause: resp.Rule.RiskDescription,
			AssessRisk: resp.Rule.VulnerabilityDescription, HowToFix: resp.Rule.FixRecommendations,
		},
		Flows: normalizeFlows(resp.Flows, paths, resp.Component.Key),
	}, nil
}

func (c *Client) TransitionIssue(ctx context.Context, key, transition string) error {
	form := url.Values{
		"issue":      {key},
		"transition": {transition},
	}
	_, err := c.postForm(ctx, "/api/issues/do_transition", form)
	return err
}

func (c *Client) ChangeHotspotStatus(ctx context.Context, key, status, resolution, comment string) error {
	form := url.Values{
		"hotspot": {key},
		"status":  {status},
	}
	if resolution != "" {
		form.Set("resolution", resolution)
	}
	if strings.TrimSpace(comment) != "" {
		form.Set("comment", strings.TrimSpace(comment))
	}
	_, err := c.postForm(ctx, "/api/hotspots/change_status", form)
	return err
}

func SortFindings(findings []model.Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := riskRank(findings[i].Risk), riskRank(findings[j].Risk)
		if ri != rj {
			return ri > rj
		}
		return findings[i].UpdateDate > findings[j].UpdateDate
	})
}

func riskRank(r model.Risk) int {
	switch r {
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

func (c *Client) getJSON(ctx context.Context, path string, q url.Values, out any) error {
	body, err := c.get(ctx, path, q)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode SonarQube response for %s: %w", path, err)
	}
	return nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values) ([]byte, error) {
	u := c.baseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "light-sonar-mcp/1")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{StatusCode: resp.StatusCode, Path: path, Body: sanitizeBody(body)}
	}
	return body, nil
}

func (c *Client) postForm(ctx context.Context, path string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "light-sonar-mcp/1")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{StatusCode: resp.StatusCode, Path: path, Body: sanitizeBody(body)}
	}
	return body, nil
}

func sanitizeBody(body []byte) string {
	s := strings.TrimSpace(string(body))
	if len(s) > 1000 {
		s = s[:1000]
	}
	return s
}

func cloneValues(in url.Values) url.Values {
	out := make(url.Values, len(in))
	for k, v := range in {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func containsKind(kinds []model.FindingKind, want model.FindingKind) bool {
	for _, k := range kinds {
		if k == want {
			return true
		}
	}
	return false
}

type paging struct {
	PageIndex int `json:"pageIndex"`
	PageSize  int `json:"pageSize"`
	Total     int `json:"total"`
}

type component struct {
	Key      string `json:"key"`
	Path     string `json:"path"`
	LongName string `json:"longName"`
}

type rawTextRange struct {
	StartLine   int `json:"startLine"`
	EndLine     int `json:"endLine"`
	StartOffset int `json:"startOffset"`
	EndOffset   int `json:"endOffset"`
}

type rawFlowLocation struct {
	Component string       `json:"component"`
	TextRange rawTextRange `json:"textRange"`
	Msg       string       `json:"msg"`
}

type rawFlow struct {
	Description string            `json:"description"`
	Type        string            `json:"type"`
	Locations   []rawFlowLocation `json:"locations"`
}

type rawImpact struct {
	SoftwareQuality string `json:"softwareQuality"`
	Severity        string `json:"severity"`
}

type rawIssue struct {
	Key                       string       `json:"key"`
	Component                 string       `json:"component"`
	Project                   string       `json:"project"`
	Rule                      string       `json:"rule"`
	IssueStatus               string       `json:"issueStatus"`
	Status                    string       `json:"status"`
	Resolution                string       `json:"resolution"`
	Impacts                   []rawImpact  `json:"impacts"`
	Severity                  string       `json:"severity"`
	Type                      string       `json:"type"`
	Message                   string       `json:"message"`
	Line                      int          `json:"line"`
	TextRange                 rawTextRange `json:"textRange"`
	CreationDate              string       `json:"creationDate"`
	UpdateDate                string       `json:"updateDate"`
	Flows                     []rawFlow    `json:"flows"`
	RuleDescriptionContextKey string       `json:"ruleDescriptionContextKey"`
}

type issuesResponse struct {
	Paging     paging      `json:"paging"`
	Issues     []rawIssue  `json:"issues"`
	Components []component `json:"components"`
}

type rawHotspot struct {
	Key                      string    `json:"key"`
	Component                string    `json:"component"`
	Project                  string    `json:"project"`
	SecurityCategory         string    `json:"securityCategory"`
	VulnerabilityProbability string    `json:"vulnerabilityProbability"`
	Status                   string    `json:"status"`
	Resolution               string    `json:"resolution"`
	Line                     int       `json:"line"`
	Message                  string    `json:"message"`
	CreationDate             string    `json:"creationDate"`
	UpdateDate               string    `json:"updateDate"`
	RuleKey                  string    `json:"ruleKey"`
	Flows                    []rawFlow `json:"flows"`
}

type hotspotsSearchResponse struct {
	Paging     paging       `json:"paging"`
	Hotspots   []rawHotspot `json:"hotspots"`
	Components []component  `json:"components"`
}

type descriptionContext struct {
	DisplayName string `json:"displayName"`
	Key         string `json:"key"`
}

type descriptionSection struct {
	Key     string              `json:"key"`
	Content string              `json:"content"`
	Context *descriptionContext `json:"context"`
}

type ruleShowResponse struct {
	Rule struct {
		Key                 string               `json:"key"`
		Name                string               `json:"name"`
		HTMLDesc            string               `json:"htmlDesc"`
		Tags                []string             `json:"tags"`
		SysTags             []string             `json:"sysTags"`
		Impacts             []rawImpact          `json:"impacts"`
		DescriptionSections []descriptionSection `json:"descriptionSections"`
	} `json:"rule"`
}

type hotspotShowResponse struct {
	Key       string    `json:"key"`
	Component component `json:"component"`
	Project   component `json:"project"`
	Rule      struct {
		Key                      string `json:"key"`
		Name                     string `json:"name"`
		SecurityCategory         string `json:"securityCategory"`
		VulnerabilityProbability string `json:"vulnerabilityProbability"`
		RiskDescription          string `json:"riskDescription"`
		VulnerabilityDescription string `json:"vulnerabilityDescription"`
		FixRecommendations       string `json:"fixRecommendations"`
	} `json:"rule"`
	Status       string       `json:"status"`
	Resolution   string       `json:"resolution"`
	Line         int          `json:"line"`
	TextRange    rawTextRange `json:"textRange"`
	Message      string       `json:"message"`
	CreationDate string       `json:"creationDate"`
	UpdateDate   string       `json:"updateDate"`
	Flows        []rawFlow    `json:"flows"`
}

func requestedIssueRisks(f model.Finding, requested []model.FindingKind) map[model.FindingKind]model.Risk {
	risks := make(map[model.FindingKind]model.Risk, len(requested))
	for _, impact := range f.Impacts {
		var kind model.FindingKind
		switch strings.ToUpper(strings.TrimSpace(impact.Quality)) {
		case "RELIABILITY":
			kind = model.KindBug
		case "SECURITY":
			kind = model.KindVulnerability
		default:
			continue
		}
		if !containsKind(requested, kind) {
			continue
		}
		if current, ok := risks[kind]; !ok || riskRank(impact.Severity) > riskRank(current) {
			risks[kind] = impact.Severity
		}
	}
	if len(risks) == 0 {
		// Legacy fallback for unusual 10.7 responses that omit impacts.
		for _, kind := range f.Kinds {
			if containsKind(requested, kind) {
				risks[kind] = f.Risk
			}
		}
	}
	return risks
}

func normalizeIssue(issue rawIssue, paths map[string]string) model.Finding {
	impacts := make([]model.Impact, 0, len(issue.Impacts))
	kinds := make([]model.FindingKind, 0, 2)
	risk := model.Risk(strings.ToUpper(issue.Severity))
	recognizedImpact := false
	for _, impact := range issue.Impacts {
		r := model.Risk(strings.ToUpper(impact.Severity))
		impacts = append(impacts, model.Impact{Quality: impact.SoftwareQuality, Severity: r})
		switch strings.ToUpper(impact.SoftwareQuality) {
		case "RELIABILITY":
			recognizedImpact = true
			kinds = appendUniqueKind(kinds, model.KindBug)
			if riskRank(r) > riskRank(risk) {
				risk = r
			}
		case "SECURITY":
			recognizedImpact = true
			kinds = appendUniqueKind(kinds, model.KindVulnerability)
			if riskRank(r) > riskRank(risk) {
				risk = r
			}
		}
	}
	if !recognizedImpact {
		risk = model.Risk(strings.ToUpper(issue.Severity))
	}
	if len(kinds) == 0 {
		switch strings.ToUpper(issue.Type) {
		case "BUG":
			kinds = append(kinds, model.KindBug)
		case "VULNERABILITY":
			kinds = append(kinds, model.KindVulnerability)
		}
	}
	status := issue.IssueStatus
	if status == "" {
		status = issue.Status
	}
	return model.Finding{
		Key: issue.Key, Kinds: kinds, Risk: risk, RiskSource: "impactSeverity",
		RuleKey: issue.Rule, Message: issue.Message, File: paths[issue.Component], Line: issue.Line,
		TextRange: normalizeTextRange(issue.TextRange), Status: status, Resolution: issue.Resolution,
		CreationDate: issue.CreationDate, UpdateDate: issue.UpdateDate, Impacts: impacts,
	}
}

func normalizeHotspot(hs rawHotspot, paths map[string]string) model.Finding {
	return model.Finding{
		Key: hs.Key, Kinds: []model.FindingKind{model.KindHotspot},
		Risk: model.Risk(strings.ToUpper(hs.VulnerabilityProbability)), RiskSource: "vulnerabilityProbability",
		RuleKey: hs.RuleKey, Message: hs.Message, File: paths[hs.Component], Line: hs.Line,
		Status: hs.Status, Resolution: hs.Resolution, CreationDate: hs.CreationDate, UpdateDate: hs.UpdateDate,
	}
}

func normalizeTextRange(r rawTextRange) *model.TextRange {
	if r.StartLine == 0 && r.EndLine == 0 && r.StartOffset == 0 && r.EndOffset == 0 {
		return nil
	}
	return &model.TextRange{StartLine: r.StartLine, EndLine: r.EndLine, StartOffset: r.StartOffset, EndOffset: r.EndOffset}
}

func normalizeFlows(flows []rawFlow, paths map[string]string, defaultComponent string) []model.Flow {
	out := make([]model.Flow, 0, len(flows))
	for _, flow := range flows {
		f := model.Flow{Description: flow.Description, Type: flow.Type, Locations: make([]model.FlowLocation, 0, len(flow.Locations))}
		for _, loc := range flow.Locations {
			componentKey := loc.Component
			if componentKey == "" {
				componentKey = defaultComponent
			}
			tr := normalizeTextRange(loc.TextRange)
			line := 0
			if tr != nil {
				line = tr.StartLine
			}
			f.Locations = append(f.Locations, model.FlowLocation{File: paths[componentKey], Line: line, TextRange: tr, Message: loc.Msg})
		}
		out = append(out, f)
	}
	return out
}

func componentPaths(components []component) map[string]string {
	out := make(map[string]string, len(components))
	for _, c := range components {
		path := c.Path
		if path == "" {
			path = c.LongName
		}
		out[c.Key] = path
	}
	return out
}

func appendUniqueKind(kinds []model.FindingKind, k model.FindingKind) []model.FindingKind {
	for _, existing := range kinds {
		if existing == k {
			return kinds
		}
	}
	return append(kinds, k)
}

func selectSection(sections []descriptionSection, key, contextKey string) string {
	var generic, first string
	for _, s := range sections {
		if s.Key != key {
			continue
		}
		if first == "" {
			first = s.Content
		}
		if s.Context == nil || s.Context.Key == "" {
			generic = s.Content
		}
		if contextKey != "" && s.Context != nil && s.Context.Key == contextKey {
			return s.Content
		}
	}
	if generic != "" {
		return generic
	}
	return first
}
