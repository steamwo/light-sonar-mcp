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
	if cfg.ProjectKey != "file-project" || cfg.ProjectKeySource != ".light-sonar-mcp.env" {
		t.Fatalf("project precedence mismatch: %+v", cfg)
	}
	if cfg.HostURL != "http://file:9000" || cfg.HostSource != ".light-sonar-mcp.env" {
		t.Fatalf("host precedence mismatch: %+v", cfg)
	}
	if cfg.Token != "file-token" || cfg.TokenSource != ".light-sonar-mcp.env" {
		t.Fatalf("token precedence mismatch: %+v", cfg)
	}
}

func TestDiscoverPropertiesOverrideGlobalEnvironment(t *testing.T) {
	dir := t.TempDir()
	props := `sonar.projectKey=epm-web
sonar.host.url=http://sonar.local:9000
sonar.token=test-token
sonar.sourceEncoding=UTF-8
`
	if err := os.WriteFile(filepath.Join(dir, "sonar-project.properties"), []byte(props), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SONAR_PROJECT_KEY", "global-project")
	t.Setenv("SONAR_HOST_URL", "http://global:9000")
	t.Setenv("SONAR_URL", "http://global-alias:9000")
	t.Setenv("SONAR_TOKEN", "global-token")
	cfg, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectKey != "epm-web" || cfg.HostURL != "http://sonar.local:9000" || cfg.Token != "test-token" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}
