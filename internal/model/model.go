package model

import "time"

type Scope string

const (
	ScopeAuto    Scope = "auto"
	ScopeCurrent Scope = "current"
	ScopeLatest  Scope = "latest"
)

type FindingKind string

const (
	KindBug           FindingKind = "BUG"
	KindVulnerability FindingKind = "VULNERABILITY"
	KindHotspot       FindingKind = "HOTSPOT"
)

type Risk string

const (
	RiskInfo    Risk = "INFO"
	RiskLow     Risk = "LOW"
	RiskMedium  Risk = "MEDIUM"
	RiskHigh    Risk = "HIGH"
	RiskBlocker Risk = "BLOCKER"
)

type RiskFilter string

const (
	RiskFilterDefault RiskFilter = "default"
	RiskFilterHigh    RiskFilter = "high"
	RiskFilterAll     RiskFilter = "all"
)

type ProjectContext struct {
	Key       string `json:"key"`
	KeySource string `json:"keySource"`
}

type ServerContext struct {
	URL     string `json:"url"`
	Version string `json:"version"`
}

type WorkspaceContext struct {
	Root         string `json:"root"`
	GitBranch    string `json:"gitBranch,omitempty"`
	DetachedHead bool   `json:"detachedHead"`
}

type ScopeContext struct {
	Requested         Scope  `json:"requested"`
	Selected          Scope  `json:"selected"`
	SonarBranch       string `json:"sonarBranch"`
	SonarBranchIsMain bool   `json:"sonarBranchIsMain"`
	AnalysisDate      string `json:"analysisDate"`
	Fallback          bool   `json:"fallback"`
	Reason            string `json:"reason,omitempty"`
}

type ConfigurationContext struct {
	HostSource    string `json:"hostSource"`
	TokenSource   string `json:"tokenSource"`
	Authenticated bool   `json:"authenticated"`
}

type Context struct {
	Server        ServerContext        `json:"server"`
	Project       ProjectContext       `json:"project"`
	Workspace     WorkspaceContext     `json:"workspace"`
	Scope         ScopeContext         `json:"scope"`
	Configuration ConfigurationContext `json:"configuration"`
}

type Impact struct {
	Quality  string `json:"quality"`
	Severity Risk   `json:"severity"`
}

type TextRange struct {
	StartLine   int `json:"startLine,omitempty"`
	EndLine     int `json:"endLine,omitempty"`
	StartOffset int `json:"startOffset,omitempty"`
	EndOffset   int `json:"endOffset,omitempty"`
}

type FlowLocation struct {
	File      string     `json:"file,omitempty"`
	Line      int        `json:"line,omitempty"`
	TextRange *TextRange `json:"textRange,omitempty"`
	Message   string     `json:"message,omitempty"`
}

type Flow struct {
	Description string         `json:"description,omitempty"`
	Type        string         `json:"type,omitempty"`
	Locations   []FlowLocation `json:"locations"`
}

type Finding struct {
	Key          string        `json:"key"`
	Kinds        []FindingKind `json:"kinds"`
	Risk         Risk          `json:"risk"`
	RiskSource   string        `json:"riskSource"`
	RuleKey      string        `json:"ruleKey"`
	Message      string        `json:"message"`
	File         string        `json:"file,omitempty"`
	Line         int           `json:"line,omitempty"`
	TextRange    *TextRange    `json:"textRange,omitempty"`
	Status       string        `json:"status,omitempty"`
	Resolution   string        `json:"resolution,omitempty"`
	CreationDate string        `json:"creationDate,omitempty"`
	UpdateDate   string        `json:"updateDate,omitempty"`
	Impacts      []Impact      `json:"impacts,omitempty"`
}

type FindingsSummary struct {
	Matched       int                 `json:"matched"`
	Returned      int                 `json:"returned"`
	MoreAvailable bool                `json:"moreAvailable"`
	ByKind        map[FindingKind]int `json:"byKind"`
}

type FindingsContext struct {
	ProjectKey   string `json:"projectKey"`
	GitBranch    string `json:"gitBranch,omitempty"`
	SonarBranch  string `json:"sonarBranch"`
	AnalysisDate string `json:"analysisDate"`
	Fallback     bool   `json:"fallback"`
}

type FindingsResult struct {
	Context  FindingsContext `json:"context"`
	Summary  FindingsSummary `json:"summary"`
	Findings []Finding       `json:"findings"`
}

type Rule struct {
	Key     string   `json:"key"`
	Name    string   `json:"name"`
	Impacts []Impact `json:"impacts,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	SysTags []string `json:"sysTags,omitempty"`
}

type Guidance struct {
	Format     string `json:"format"`
	RootCause  string `json:"rootCause,omitempty"`
	AssessRisk string `json:"assessRisk,omitempty"`
	HowToFix   string `json:"howToFix,omitempty"`
	ContextKey string `json:"contextKey,omitempty"`
}

type FindingDetail struct {
	Finding  Finding  `json:"finding"`
	Rule     Rule     `json:"rule"`
	Guidance Guidance `json:"guidance"`
	Flows    []Flow   `json:"flows,omitempty"`
}

type FindingAction string

const (
	ActionFalsePositive FindingAction = "false_positive"
	ActionAccept        FindingAction = "accept"
	ActionSafe          FindingAction = "safe"
	ActionFixed         FindingAction = "fixed"
	ActionAcknowledged  FindingAction = "acknowledged"
	ActionReopen        FindingAction = "reopen"
)

type FindingStatusUpdate struct {
	Key        string        `json:"key"`
	Kind       FindingKind   `json:"kind"`
	Action     FindingAction `json:"action"`
	Status     string        `json:"status,omitempty"`
	Resolution string        `json:"resolution,omitempty"`
}

type Branch struct {
	Name         string
	IsMain       bool
	AnalysisDate string
}

func (b Branch) ParsedAnalysisDate() time.Time {
	for _, layout := range []string{"2006-01-02T15:04:05-0700", time.RFC3339, time.RFC3339Nano} {
		if t, err := time.Parse(layout, b.AnalysisDate); err == nil {
			return t
		}
	}
	return time.Time{}
}
