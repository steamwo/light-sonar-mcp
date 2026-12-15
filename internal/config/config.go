package config

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/steamwo/light-sonar-mcp/internal/apperr"
)

type Config struct {
	HostURL          string
	Token            string
	ProjectKey       string
	HostSource       string
	TokenSource      string
	ProjectKeySource string
}

func Discover(repoRoot string) (Config, error) {
	props, err := parseProperties(filepath.Join(repoRoot, "sonar-project.properties"))
	if err != nil {
		return Config{}, err
	}
	envFile, err := parseEnvFile(filepath.Join(repoRoot, ".light-sonar-mcp.env"))
	if err != nil {
		return Config{}, err
	}

	cfg := Config{}
	// Process environment is the global/default configuration. Repository-local
	// configuration intentionally overrides it.
	applyProcessEnv(&cfg)
	applyProperties(&cfg, props)
	applyEnvFile(&cfg, envFile)

	cfg.HostURL = strings.TrimRight(strings.TrimSpace(cfg.HostURL), "/")
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.ProjectKey = strings.TrimSpace(cfg.ProjectKey)

	if cfg.ProjectKey == "" {
		return Config{}, apperr.WithHint(
			apperr.New(apperr.CodeProjectKeyNotFound, "SonarQube project key was not found for this repository"),
			"Set SONAR_PROJECT_KEY, .light-sonar-mcp.env, or sonar.projectKey in sonar-project.properties.",
		)
	}
	if cfg.HostURL == "" || cfg.Token == "" {
		missing := make([]string, 0, 2)
		if cfg.HostURL == "" {
			missing = append(missing, "SonarQube URL")
		}
		if cfg.Token == "" {
			missing = append(missing, "SonarQube token")
		}
		return Config{}, apperr.WithHint(
			apperr.New(apperr.CodeSonarConfigMissing, "missing "+strings.Join(missing, " and ")),
			"Configure SONAR_HOST_URL/SONAR_URL and SONAR_TOKEN globally, or provide compatible values in the project configuration.",
		)
	}
	if err := validateHostURL(cfg.HostURL); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func applyProperties(cfg *Config, props map[string]string) {
	if v := props["sonar.host.url"]; v != "" {
		cfg.HostURL, cfg.HostSource = v, "sonar-project.properties"
	}
	if v := firstNonEmpty(props["sonar.token"], props["sonar.login"]); v != "" {
		cfg.Token, cfg.TokenSource = v, "sonar-project.properties"
	}
	if v := props["sonar.projectKey"]; v != "" {
		cfg.ProjectKey, cfg.ProjectKeySource = v, "sonar-project.properties"
	}
}

func applyEnvFile(cfg *Config, m map[string]string) {
	if v := firstNonEmpty(m["SONAR_HOST_URL"], m["SONAR_URL"]); v != "" {
		cfg.HostURL, cfg.HostSource = v, ".light-sonar-mcp.env"
	}
	if v := m["SONAR_TOKEN"]; v != "" {
		cfg.Token, cfg.TokenSource = v, ".light-sonar-mcp.env"
	}
	if v := m["SONAR_PROJECT_KEY"]; v != "" {
		cfg.ProjectKey, cfg.ProjectKeySource = v, ".light-sonar-mcp.env"
	}
}

func applyProcessEnv(cfg *Config) {
	if v := firstNonEmpty(os.Getenv("SONAR_HOST_URL"), os.Getenv("SONAR_URL")); v != "" {
		if os.Getenv("SONAR_HOST_URL") != "" {
			cfg.HostSource = "SONAR_HOST_URL"
		} else {
			cfg.HostSource = "SONAR_URL"
		}
		cfg.HostURL = v
	}
	if v := os.Getenv("SONAR_TOKEN"); v != "" {
		cfg.Token, cfg.TokenSource = v, "SONAR_TOKEN"
	}
	if v := os.Getenv("SONAR_PROJECT_KEY"); v != "" {
		cfg.ProjectKey, cfg.ProjectKeySource = v, "SONAR_PROJECT_KEY"
	}
}

func validateHostURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return apperr.New(apperr.CodeSonarConfigMissing, "SonarQube URL must be an absolute http:// or https:// URL")
	}
	return nil
}

func parseEnvFile(path string) (map[string]string, error) {
	result := map[string]string{}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	defer f.Close()

	allowed := map[string]bool{
		"SONAR_PROJECT_KEY": true,
		"SONAR_HOST_URL":    true,
		"SONAR_URL":         true,
		"SONAR_TOKEN":       true,
	}
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if !allowed[key] {
			continue
		}
		result[key] = trimOptionalQuotes(strings.TrimSpace(value))
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return result, nil
}

func parseProperties(path string) (map[string]string, error) {
	result := map[string]string{}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	defer f.Close()

	allowed := map[string]bool{
		"sonar.projectKey": true,
		"sonar.host.url":   true,
		"sonar.token":      true,
		"sonar.login":      true,
	}

	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		idx := strings.IndexAny(line, "=:")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		if !allowed[key] {
			continue
		}
		result[key] = strings.TrimSpace(line[idx+1:])
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return result, nil
}

func trimOptionalQuotes(v string) string {
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
