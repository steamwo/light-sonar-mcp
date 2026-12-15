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
