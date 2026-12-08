package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mcpFixture points the default config lookup at the fixture, since an agent
// cannot name a config.
func mcpFixture(t *testing.T) (cfg, dir string) {
	t.Helper()
	cfg, dir = fixture(t)
	t.Setenv(envConfig, cfg)
	return cfg, dir
}

func TestMCPPlanThenApplyByID(t *testing.T) {
	_, dir := mcpFixture(t)
	s := mcpServer(t.TempDir())
	text, err := s.Call("plan", nil)
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		ID   string `json:"plan_id"`
		Plan struct{ Changes int }
	}
	if err := json.Unmarshal([]byte(text), &reply); err != nil || reply.Plan.Changes != 2 {
		t.Fatalf("plan %q: %v", text, err)
	}
	if text, err = s.Call("apply", map[string]any{"plan_id": reply.ID}); err != nil || !strings.Contains(text, "applied and verified") {
		t.Fatalf("apply %q: %v", text, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "llms.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Call("apply", map[string]any{"plan_id": reply.ID}); err == nil {
		t.Fatal("a plan_id applied twice")
	}
	if text, err := s.Call("status", nil); err != nil || !strings.Contains(text, `"target": "example"`) {
		t.Fatalf("status %q: %v", text, err)
	}
}

func TestMCPAudit(t *testing.T) {
	mcpFixture(t)
	text, err := mcpServer(t.TempDir()).Call("audit", nil)
	if err != nil || !strings.Contains(text, `"check": "ai.crawler.allowed"`) {
		t.Fatalf("audit %q: %v", text, err)
	}
}

// A config names the directories apply writes to, so an agent must not pick
// one: a config input is ignored and the default lookup is used.
func TestMCPIgnoresAConfigInput(t *testing.T) {
	real, _ := mcpFixture(t)
	other, _ := fixture(t)
	s := mcpServer(t.TempDir())
	for _, tool := range s.Tools {
		for _, p := range tool.Props {
			if p.Name == "config" || p.Flag == "config" {
				t.Errorf("tool %s takes a config", tool.Name)
			}
		}
	}
	text, err := s.Call("validate", map[string]any{"config": other})
	if err != nil || !strings.Contains(text, real+":") || strings.Contains(text, other) {
		t.Fatalf("validate read the agent's config: %q %v", text, err)
	}
}
