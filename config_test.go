package main

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func parseConfig(t *testing.T, env map[string]string) (*Config, error) {
	t.Helper()
	for k, v := range env {
		t.Setenv(k, v)
	}
	p, c := newParser()
	_, err := p.Parse([]string{"version"})
	return &c.Config, err
}

// The environment variables are the deployment contract.
func TestConfigEnv(t *testing.T) {
	cfg, err := parseConfig(t, map[string]string{
		"VITRINE_ADDR":                   "", // "" counts as unset
		"PORT":                           "9000",
		"VITRINE_OIDC_SCOPES":            "",
		"VITRINE_DISABLE_PUBLIC_SHARING": "",
		"VITRINE_ALLOW_SIGNIN":           "a@b.com,@foo.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != "0.0.0.0:9000" || cfg.OIDCScopes != "openid email profile" ||
		!slices.Equal(cfg.AllowSignIn, []string{"a@b.com", "@foo.com"}) || len(cfg.CDNs) != 7 {
		t.Errorf("config: %+v", cfg)
	}
}

// Values vitrine would misread stop it instead.
func TestConfigRefuses(t *testing.T) {
	for k, v := range map[string]string{
		"VITRINE_ALLOW_SIGNIN": "@NVIDIA.com",      // matching is lowercase
		"VITRINE_CREATORS":     "a@x.com, b@x.com", // space
		"VITRINE_ALLOW_GROUPS": "a,,b",
		"VITRINE_BASE_URL":     "https://x.example/",
		"VITRINE_SESSION_TTL":  "0s",
	} {
		t.Run(k, func(t *testing.T) {
			if _, err := parseConfig(t, map[string]string{k: v}); err == nil || !strings.Contains(err.Error(), k) {
				t.Errorf("%s=%q: got %v", k, v, err)
			}
		})
	}
}

// The book names every setting and every agent tool.
func TestDocsComplete(t *testing.T) {
	settings, err := os.ReadFile("docs/src/running/settings.md")
	if err != nil {
		t.Fatal(err)
	}
	c := reflect.TypeFor[Config]()
	for i := range c.NumField() {
		if env := c.Field(i).Tag.Get("env"); !strings.Contains(string(settings), "| `"+env+"` |") {
			t.Errorf("docs/src/running/settings.md: %s is missing", env)
		}
	}
	tools, err := os.ReadFile("docs/src/using/tools.md")
	if err != nil {
		t.Fatal(err)
	}
	for name := range knownTools {
		if !strings.Contains(string(tools), "| `"+name+"` |") {
			t.Errorf("docs/src/using/tools.md: %s is missing", name)
		}
	}
}
