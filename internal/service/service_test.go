package service

import (
	"testing"

	"github.com/steamwo/light-sonar-mcp/internal/apperr"
	"github.com/steamwo/light-sonar-mcp/internal/gitctx"
	"github.com/steamwo/light-sonar-mcp/internal/model"
)

func TestResolveScopeAutoCurrent(t *testing.T) {
	branches := []model.Branch{
		{Name: "main", IsMain: true, AnalysisDate: "2026-12-01T10:00:00+0000"},
		{Name: "feature/x", AnalysisDate: "2026-12-02T10:00:00+0000"},
	}
	got, err := resolveScope(model.ScopeAuto, gitctx.Context{Branch: "feature/x"}, branches)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selected != model.ScopeCurrent || got.SonarBranch != "feature/x" || got.Fallback {
		t.Fatalf("unexpected scope: %+v", got)
	}
}

func TestResolveScopeAutoFallsBackLatest(t *testing.T) {
	branches := []model.Branch{
		{Name: "main", IsMain: true, AnalysisDate: "2026-12-03T10:00:00+0000"},
		{Name: "develop", AnalysisDate: "2026-12-02T10:00:00+0000"},
	}
	got, err := resolveScope(model.ScopeAuto, gitctx.Context{Branch: "feature/missing"}, branches)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selected != model.ScopeLatest || got.SonarBranch != "main" || !got.Fallback {
		t.Fatalf("unexpected scope: %+v", got)
	}
}

func TestResolveScopeCurrentDoesNotFallback(t *testing.T) {
	branches := []model.Branch{{Name: "main", IsMain: true, AnalysisDate: "2026-12-03T10:00:00+0000"}}
	_, err := resolveScope(model.ScopeCurrent, gitctx.Context{Branch: "feature/missing"}, branches)
	var appErr *apperr.Error
	if err == nil || !asAppError(err, &appErr) || appErr.Code != apperr.CodeCurrentBranchNotAnalyzed {
		t.Fatalf("unexpected error: %v", err)
	}
}

func asAppError(err error, target **apperr.Error) bool {
	e, ok := err.(*apperr.Error)
	if ok {
		*target = e
	}
	return ok
}


func TestEffectiveRiskDefaults(t *testing.T) {
	if got := effectiveRisk(model.KindBug, model.RiskFilterDefault, nil); got != model.RiskFilterHigh {
		t.Fatalf("BUG default = %q, want high", got)
	}
	if got := effectiveRisk(model.KindVulnerability, model.RiskFilterDefault, nil); got != model.RiskFilterAll {
		t.Fatalf("VULNERABILITY default = %q, want all", got)
	}
	if got := effectiveRisk(model.KindHotspot, model.RiskFilterDefault, nil); got != model.RiskFilterAll {
		t.Fatalf("HOTSPOT default = %q, want all", got)
	}
}

func TestEffectiveRiskGlobalOverride(t *testing.T) {
	for _, kind := range []model.FindingKind{model.KindBug, model.KindVulnerability, model.KindHotspot} {
		if got := effectiveRisk(kind, model.RiskFilterHigh, nil); got != model.RiskFilterHigh {
			t.Fatalf("%s global high override = %q", kind, got)
		}
		if got := effectiveRisk(kind, model.RiskFilterAll, nil); got != model.RiskFilterAll {
			t.Fatalf("%s global all override = %q", kind, got)
		}
	}
}

func TestEffectiveRiskPerKindOverridesConversationPolicy(t *testing.T) {
	overrides := map[model.FindingKind]model.RiskFilter{
		model.KindBug:           model.RiskFilterAll,
		model.KindVulnerability: model.RiskFilterHigh,
	}
	if got := effectiveRisk(model.KindBug, model.RiskFilterHigh, overrides); got != model.RiskFilterAll {
		t.Fatalf("BUG per-kind override = %q, want all", got)
	}
	if got := effectiveRisk(model.KindVulnerability, model.RiskFilterAll, overrides); got != model.RiskFilterHigh {
		t.Fatalf("VULNERABILITY per-kind override = %q, want high", got)
	}
	if got := effectiveRisk(model.KindHotspot, model.RiskFilterHigh, overrides); got != model.RiskFilterHigh {
		t.Fatalf("HOTSPOT should fall back to global override, got %q", got)
	}
}

func TestMergeFindingCombinesPerKindMatchesAndKeepsHighestRisk(t *testing.T) {
	existing := model.Finding{
		Key: "issue-multi", Kinds: []model.FindingKind{model.KindBug},
		Risk: model.RiskLow, RiskSource: "impactSeverity",
	}
	incoming := model.Finding{
		Key: "issue-multi", Kinds: []model.FindingKind{model.KindVulnerability},
		Risk: model.RiskHigh, RiskSource: "impactSeverity",
	}

	mergeFinding(&existing, incoming)

	if len(existing.Kinds) != 2 || existing.Kinds[0] != model.KindBug || existing.Kinds[1] != model.KindVulnerability {
		t.Fatalf("merged kinds = %v, want BUG and VULNERABILITY", existing.Kinds)
	}
	if existing.Risk != model.RiskHigh {
		t.Fatalf("merged risk = %q, want HIGH", existing.Risk)
	}
}

func TestMergeFindingDoesNotDuplicateKindsOrDowngradeRisk(t *testing.T) {
	existing := model.Finding{
		Key: "issue-multi", Kinds: []model.FindingKind{model.KindBug},
		Risk: model.RiskBlocker, RiskSource: "impactSeverity",
	}
	incoming := model.Finding{
		Key: "issue-multi", Kinds: []model.FindingKind{model.KindBug, model.KindVulnerability},
		Risk: model.RiskLow, RiskSource: "impactSeverity",
	}

	mergeFinding(&existing, incoming)

	if len(existing.Kinds) != 2 || existing.Kinds[0] != model.KindBug || existing.Kinds[1] != model.KindVulnerability {
		t.Fatalf("merged kinds = %v, want unique BUG and VULNERABILITY", existing.Kinds)
	}
	if existing.Risk != model.RiskBlocker {
		t.Fatalf("merged risk = %q, want BLOCKER", existing.Risk)
	}
}

