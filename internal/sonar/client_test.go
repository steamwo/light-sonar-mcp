package sonar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/steamwo/light-sonar-mcp/internal/model"
)

func TestSearchIssuesUsesSonar107ImpactAPI(t *testing.T) {
	var gotQuery map[string][]string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/issues/search" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("missing auth header")
		}
		gotQuery = r.URL.Query()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"paging": map[string]any{"pageIndex": 1, "pageSize": 50, "total": 1},
			"issues": []any{map[string]any{
				"key": "issue-1", "component": "project:src/a.go", "project": "project", "rule": "go:S1",
				"issueStatus": "OPEN", "message": "bad", "line": 10,
				"impacts": []any{map[string]any{"softwareQuality": "SECURITY", "severity": "HIGH"}},
			}},
			"components": []any{map[string]any{"key": "project:src/a.go", "path": "src/a.go"}},
		})
	}))
	defer ts.Close()

	c := NewClient(ts.URL, "token")
	res, err := c.SearchIssues(context.Background(), IssueSearchOptions{
		ProjectKey: "project", Branch: "feature/x", Kinds: []model.FindingKind{model.KindVulnerability}, Risk: model.RiskFilterHigh, Limit: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery["components"][0] != "project" || gotQuery["impactSoftwareQualities"][0] != "SECURITY" || gotQuery["impactSeverities"][0] != "HIGH,BLOCKER" {
		t.Fatalf("unexpected query: %#v", gotQuery)
	}
	if gotQuery["branch"][0] != "feature/x" {
		t.Fatalf("branch missing: %#v", gotQuery)
	}
	if res.Matched != 1 || len(res.Findings) != 1 || res.Findings[0].File != "src/a.go" || res.Findings[0].Kinds[0] != model.KindVulnerability {
		t.Fatalf("unexpected result: %+v", res)
	}
}


func TestSearchIssuesFiltersEachRequestedImpactIndependently(t *testing.T) {
	tests := []struct {
		name         string
		kinds        []model.FindingKind
		risk         model.RiskFilter
		wantQualities string
		wantKinds    []model.FindingKind
		wantRisk     model.Risk
	}{
		{
			name: "all keeps only the requested low bug impact",
			kinds: []model.FindingKind{model.KindBug}, risk: model.RiskFilterAll,
			wantQualities: "RELIABILITY", wantKinds: []model.FindingKind{model.KindBug}, wantRisk: model.RiskLow,
		},
		{
			name: "high does not let a high vulnerability rescue a low bug",
			kinds: []model.FindingKind{model.KindBug}, risk: model.RiskFilterHigh,
			wantQualities: "RELIABILITY",
		},
		{
			name: "high keeps only the high vulnerability impact",
			kinds: []model.FindingKind{model.KindBug, model.KindVulnerability}, risk: model.RiskFilterHigh,
			wantQualities: "RELIABILITY,SECURITY", wantKinds: []model.FindingKind{model.KindVulnerability}, wantRisk: model.RiskHigh,
		},
		{
			name: "all keeps both impacts and reports their highest risk",
			kinds: []model.FindingKind{model.KindBug, model.KindVulnerability}, risk: model.RiskFilterAll,
			wantQualities: "RELIABILITY,SECURITY", wantKinds: []model.FindingKind{model.KindBug, model.KindVulnerability}, wantRisk: model.RiskHigh,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/issues/search" {
					t.Fatalf("unexpected path: %s", r.URL.Path)
				}
				if got := r.URL.Query().Get("impactSoftwareQualities"); got != tt.wantQualities {
					t.Fatalf("impactSoftwareQualities = %q, want %q", got, tt.wantQualities)
				}
				if tt.risk == model.RiskFilterHigh {
					if got := r.URL.Query().Get("impactSeverities"); got != "HIGH,BLOCKER" {
						t.Fatalf("impactSeverities = %q, want HIGH,BLOCKER", got)
					}
				} else if got := r.URL.Query().Get("impactSeverities"); got != "" {
					t.Fatalf("unexpected impactSeverities filter: %q", got)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"paging": map[string]any{"pageIndex": 1, "pageSize": 10, "total": 1},
					"issues": []any{map[string]any{
						"key": "issue-multi", "component": "project:src/a.go", "project": "project",
						"rule": "go:S1", "issueStatus": "OPEN", "message": "multi-impact", "line": 10,
						"impacts": []any{
							map[string]any{"softwareQuality": "RELIABILITY", "severity": "LOW"},
							map[string]any{"softwareQuality": "SECURITY", "severity": "HIGH"},
						},
					}},
					"components": []any{map[string]any{"key": "project:src/a.go", "path": "src/a.go"}},
				})
			}))
			defer ts.Close()

			res, err := NewClient(ts.URL, "token").SearchIssues(context.Background(), IssueSearchOptions{
				ProjectKey: "project", Kinds: tt.kinds, Risk: tt.risk, Limit: 10,
			})
			if err != nil {
				t.Fatal(err)
			}
			wantFindingCount := 0
			if len(tt.wantKinds) > 0 {
				wantFindingCount = 1
			}
			if len(res.Findings) != wantFindingCount {
				t.Fatalf("got %d findings, want %d: %+v", len(res.Findings), wantFindingCount, res.Findings)
			}
			if wantFindingCount == 0 {
				return
			}
			got := res.Findings[0]
			if len(got.Kinds) != len(tt.wantKinds) {
				t.Fatalf("got kinds %v, want %v", got.Kinds, tt.wantKinds)
			}
			for i, kind := range tt.wantKinds {
				if got.Kinds[i] != kind {
					t.Fatalf("got kinds %v, want %v", got.Kinds, tt.wantKinds)
				}
			}
			if got.Risk != tt.wantRisk {
				t.Fatalf("got risk %q, want %q", got.Risk, tt.wantRisk)
			}
		})
	}
}

func TestSearchIssuesOmitsBranchForMain(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("branch") != "" {
			t.Fatalf("main branch must not be sent explicitly")
		}
		_, _ = w.Write([]byte(`{"paging":{"pageIndex":1,"pageSize":10,"total":0},"issues":[],"components":[]}`))
	}))
	defer ts.Close()
	c := NewClient(ts.URL, "token")
	_, err := c.SearchIssues(context.Background(), IssueSearchOptions{ProjectKey: "p", Branch: "main", BranchMain: true, Kinds: []model.FindingKind{model.KindBug}, Risk: model.RiskFilterHigh, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGetHotspotRejectsOtherProject(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{
			"key":"hs-1",
			"project":{"key":"other"},
			"component":{"key":"other:src/a.go","path":"src/a.go"},
			"rule":{"key":"go:S2","name":"rule","vulnerabilityProbability":"HIGH"},
			"status":"TO_REVIEW","message":"review"
		}`))
	}))
	defer ts.Close()
	c := NewClient(ts.URL, "token")
	detail, err := c.GetHotspot(context.Background(), "current", "hs-1")
	if err != nil {
		t.Fatal(err)
	}
	if detail != nil {
		t.Fatalf("cross-project hotspot must be rejected")
	}
}


func TestTransitionIssueUsesSonar107DoTransition(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/issues/do_transition" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("missing auth header")
		}
		if got := r.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Fatalf("unexpected content type: %s", got)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("issue") != "issue-1" || r.Form.Get("transition") != "falsepositive" {
			t.Fatalf("unexpected form: %#v", r.Form)
		}
		_, _ = w.Write([]byte(`{"issue":{"key":"issue-1"}}`))
	}))
	defer ts.Close()

	c := NewClient(ts.URL, "token")
	if err := c.TransitionIssue(context.Background(), "issue-1", "falsepositive"); err != nil {
		t.Fatal(err)
	}
}

func TestChangeHotspotStatusUsesSonar107Endpoint(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/hotspots/change_status" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Form.Get("hotspot") != "hs-1" || r.Form.Get("status") != "REVIEWED" || r.Form.Get("resolution") != "SAFE" {
			t.Fatalf("unexpected form: %#v", r.Form)
		}
		if r.Form.Get("comment") != "reviewed against local source" {
			t.Fatalf("unexpected comment: %#v", r.Form)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	c := NewClient(ts.URL, "token")
	if err := c.ChangeHotspotStatus(context.Background(), "hs-1", "REVIEWED", "SAFE", "reviewed against local source"); err != nil {
		t.Fatal(err)
	}
}
