package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestDoctorFixCodexHooksRepairsAndStripsLegacyPermissionRequest(t *testing.T) {
	home := t.TempDir()
	codexHome := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".persona")
	bin := filepath.Join(home, "personad")
	hooksPath := filepath.Join(codexHome, "hooks.json")

	// Seed a legacy Persona PermissionRequest hook plus a user hook.
	seed := `{
  "hooks": {
    "PermissionRequest": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "/usr/local/bin/user-guard", "async": false, "timeout": 10},
          {"type": "command", "command": "exec /usr/local/bin/personad codex-hook --home /tmp/p", "async": false, "timeout": 30}
        ]
      }
    ]
  }
}`
	if err := os.WriteFile(hooksPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}

	n := &Node{home: home, dir: dir, bin: bin}
	opts := DoctorOptions{
		Dir:           dir,
		Bin:           bin,
		CodexHooks:    n.codexHooksCheckIn,
		CodexHooksFix: n.fixCodexHooks,
		Fix:           true,
	}

	rep := RunDoctor(context.Background(), opts)
	if !slices.Contains(rep.Fixed, codexHooksCheckName) {
		t.Fatalf("expected %q in rep.Fixed, got %v", codexHooksCheckName, rep.Fixed)
	}

	body, err := os.ReadFile(hooksPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Hooks map[string][]struct {
			Hooks []json.RawMessage `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		t.Fatalf("unmarshal hooks.json: %v", err)
	}
	// Legacy Persona PermissionRequest must be stripped, user hook preserved.
	for _, g := range parsed.Hooks["PermissionRequest"] {
		for _, raw := range g.Hooks {
			if personaCodexHook(raw) {
				t.Fatalf("legacy Persona PermissionRequest hook was not removed: %s", body)
			}
		}
	}
	if len(parsed.Hooks["PermissionRequest"]) != 1 {
		t.Fatalf("expected user PermissionRequest hook to be preserved: %s", body)
	}
	// All async observation events must be installed.
	for _, ev := range codexHookEvents {
		if len(parsed.Hooks[ev]) == 0 {
			t.Fatalf("missing repaired async hook event %s: %s", ev, body)
		}
	}
}

// doctorNodeWithRemovedHome remembers two Codex homes: one removed after it was listed, and one that exists without hooks.
func doctorNodeWithRemovedHome(t *testing.T) (n *Node, removed, bare string) {
	t.Helper()
	root := realPath(t.TempDir())
	removed = mkdir(t, filepath.Join(root, "removed"))
	bare = mkdir(t, filepath.Join(root, "bare"))
	n = &Node{home: t.TempDir(), dir: t.TempDir(), bin: "personad",
		codices: &codexRegistry{config: proto.CodexConfig{Homes: []string{removed, bare}}}}
	if err := os.Rename(removed, filepath.Join(root, "archived")); err != nil {
		t.Fatal(err)
	}
	return n, removed, bare
}

func TestCodexHooksDoctorCheckSkipsRemovedHome(t *testing.T) {
	n, removed, bare := doctorNodeWithRemovedHome(t)
	c, ok := n.codexHooksCheckIn(context.Background(), "en")
	if !ok || c.Status != DoctorWarn || len(c.Items) != 1 || !strings.Contains(c.Items[0], bare) || strings.Contains(c.Items[0], removed) {
		t.Fatalf("doctor should warn only about the existing home without hooks: %+v, shown=%v", c, ok)
	}
}

func TestDoctorFixCodexHooksDoesNotRecreateRemovedHome(t *testing.T) {
	n, removed, bare := doctorNodeWithRemovedHome(t)
	if fixed, err := n.fixCodexHooks(context.Background()); err != nil || !fixed {
		t.Fatalf("fix = %v, %v", fixed, err)
	}
	if _, err := os.Lstat(removed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("doctor fix recreated the removed home: %v", err)
	}
	var installed bool
	if issues := codexHooksFileIssues(bare, "en", &installed); len(issues) != 0 || !installed {
		t.Fatalf("doctor fix did not repair the existing home: %v", issues)
	}
}
