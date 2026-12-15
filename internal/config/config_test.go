package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverPrecedence(t *testing.T) {
	dir := t.TempDir()
	props := `sonar.projectKey=props-project
sonar.host.url=http://props:9000
sonar.token=props-token
sonar.sources=.
`
	if err := os.WriteFile(filepath.Join(dir, "sonar-project.properties"), []byte(props), 0o600); err != nil {
		t.Fatal(err)
	}
	envFile := `SONAR_PROJECT_KEY=file-project
SONAR_HOST_URL=http://file:9000
SONAR_TOKEN=file-token
IGNORED_SECRET=must-not-load
`
	if err := os.WriteFile(filepath.Join(dir, ".light-sonar-mcp.env"), []byte(envFile), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("SONAR_PROJECT_KEY", "env-project")
	t.Setenv("SONAR_HOST_URL", "http://env:9000")
	t.Setenv("SONAR_URL", "http://alias:9000")
	t.Setenv("SONAR_TOKEN", "env-token")

	cfg, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectKey != "env-project" || cfg.ProjectKeySource != "SONAR_PROJECT_KEY" {
		t.Fatalf("project precedence mismatch: %+v", cfg)
	}
	if cfg.HostURL != "http://env:9000" || cfg.HostSource != "SONAR_HOST_URL" {
		t.Fatalf("host precedence mismatch: %+v", cfg)
	}
	if cfg.Token != "env-token" || cfg.TokenSource != "SONAR_TOKEN" {
		t.Fatalf("token precedence mismatch: %+v", cfg)
	}
}

func TestDiscoverFallsBackToProperties(t *testing.T) {
	dir := t.TempDir()
	props := `sonar.projectKey=epm-web
sonar.host.url=http://sonar.local:9000
sonar.token=test-token
sonar.sourceEncoding=UTF-8
`
	if err := os.WriteFile(filepath.Join(dir, "sonar-project.properties"), []byte(props), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"SONAR_PROJECT_KEY", "SONAR_HOST_URL", "SONAR_URL", "SONAR_TOKEN"} {
		t.Setenv(key, "")
	}
	cfg, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectKey != "epm-web" || cfg.HostURL != "http://sonar.local:9000" || cfg.Token != "test-token" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}
