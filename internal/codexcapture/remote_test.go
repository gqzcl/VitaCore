package codexcapture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteConfigBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "remote.json")
	if _, err := LoadRemote("relative.json"); err == nil {
		t.Fatal("must not use workspace-relative config")
	}
	config := map[string]string{"endpoint": "https://example.org/mcp", "device_key": "example-device-key", "project_root": "/projects"}
	load := func() (*Remote, error) {
		t.Helper()
		raw, _ := json.Marshal(config)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		return LoadRemote(path)
	}
	valid, err := load()
	if err != nil || valid.ChatRoot != "" {
		t.Fatal("project-only config failed", err)
	}
	for _, tc := range []struct{ key, val string }{
		{"endpoint", "http://example.org/mcp"}, {"endpoint", "https://example.org/admin"},
		{"endpoint", "https://example.org/mcp?mode=casual_chat"}, {"endpoint", "https://key@example.org/mcp"},
		{"device_key", ""}, {"device_key", "invalid\r\nheader"}, {"project_root", "."}, {"project_root", "/"},
		{"project_root", ""}, {"chat_root", "relative"}, {"unexpected", "example-device-key"},
	} {
		old, existed := config[tc.key]
		config[tc.key] = tc.val
		if _, err := load(); err == nil || strings.Contains(err.Error(), "example-device-key") {
			t.Fatalf("bad %s validation", tc.key)
		}
		if existed {
			config[tc.key] = old
		} else {
			delete(config, tc.key)
		}
	}
	config["device_key"] = "other-account"
	other, err := load()
	if err != nil || valid.QueueName("/projects") == other.QueueName("/projects") || valid.QueueName("/projects") == valid.QueueName("/other") {
		t.Fatal("queue scope collision", err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadRemote(path); err == nil {
		t.Fatal("readable credentials accepted")
	}
	raw, _ := json.Marshal(map[string]any{
		"endpoint": "https://example.org/mcp", "device_key": "example-device-key",
		"project_root": "/projects", "capture_all": true,
	})
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	all, err := LoadRemote(path)
	if err != nil || !all.CaptureAll {
		t.Fatalf("expected capture_all=true, got err=%v all=%+v", err, all)
	}
}
