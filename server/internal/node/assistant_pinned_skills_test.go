package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

func TestAssistantPreparePinnedSkillInstructions(t *testing.T) {
	n, _ := testNode(t)
	root := t.TempDir()
	t.Setenv("PERSONA_SKILLS_DIR", root)
	path := filepath.Join(root, "review", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("---\nname: review\ndescription: Check the change's behavior.\n---\nPRIVATE BODY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const claude = "# Owner instructions\n\nText.\n"
	const agents = "# Other runtimes\n\nText.\n"
	params := map[string]any{"dir": ".persona/assistant", "claude_md": claude,
		"non_claude_instructions": nodeproto.AssistantInstructionVariants{Full: agents}}
	prepare := func() string {
		t.Helper()
		out, err := n.handle(t.Context(), "assistant.prepare", mustJSON(params))
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)["cwd"].(string)
	}
	read := func(dir, name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cwd := prepare()
	if read(cwd, "CLAUDE.md") != claude || read(cwd, "AGENTS.md") != agents {
		t.Fatal("the default prepare changed instruction bytes")
	}
	pins := assistantwire.PinnedSkillSelection{Names: []string{"review"}, Language: "en"}
	params["pinned_skills"] = pins
	prepare()
	actual := strings.TrimPrefix(read(cwd, "CLAUDE.md"), claude)
	report := n.cliCapabilities(assistantwire.CLICapabilitiesRequest{Launcher: "codex", PinnedSkills: pins}).SkillSummaries
	if report == nil || len(actual) != report.Bytes || !strings.Contains(actual, "Check the change's behavior.") ||
		strings.Contains(actual, "PRIVATE BODY") || read(cwd, "AGENTS.md") != agents+actual {
		t.Fatal("prepared instructions disagree with the redacted byte report")
	}
	delete(params, "pinned_skills")
	prepare()
	if read(cwd, "CLAUDE.md") != claude || read(cwd, "AGENTS.md") != agents {
		t.Fatal("unpinning did not restore the original instruction bytes")
	}
}

// Pinned built-ins use the directory's own provisioning as skills.list does: persona-settings while settings_v2 is not
// false and persona-work while the work guide is sent, in the prepared instructions and in the CLI inventory report.
func TestAssistantPreparePinnedBuiltinsFollowTheDirectorysSelection(t *testing.T) {
	t.Setenv("PERSONA_SKILLS_DIR", t.TempDir())
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	n, _ := testNode(t)
	pins := assistantwire.PinnedSkillSelection{Names: []string{"persona-settings", "persona-work"}, Language: "en"}
	const settingsDescription = "Use when asked to find, read, change, copy, or reset any Persona setting."
	const workDescription = "Use for complex delegation, reviews, repository bindings"
	prepare := func(params map[string]any) string {
		t.Helper()
		params["dir"], params["claude_md"], params["pinned_skills"] = ".persona/assistant", "# Owner instructions\n", pins
		out, err := n.handle(t.Context(), "assistant.prepare", mustJSON(params))
		if err != nil {
			t.Fatal(err)
		}
		return out.(map[string]any)["cwd"].(string)
	}
	check := func(cwd string, wantSettings, wantWork bool) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(cwd, "CLAUDE.md"))
		if err != nil {
			t.Fatal(err)
		}
		instructions := string(b)
		for _, in := range []assistantwire.CLICapabilitiesRequest{{Launcher: "codex", Cwd: cwd, PinnedSkills: pins}, {Launcher: "codex", PinnedSkills: pins}} {
			report := n.cliCapabilities(in).SkillSummaries
			if report == nil || len(report.Items) != 2 {
				t.Fatalf("report: %+v", report)
			}
			status := map[string]assistantwire.PinnedSkillStatus{}
			for _, item := range report.Items {
				status[item.Name] = item.Status
			}
			if (status["persona-settings"] == assistantwire.PinnedSkillIncluded) != wantSettings ||
				(status["persona-work"] == assistantwire.PinnedSkillIncluded) != wantWork ||
				(!wantSettings && status["persona-settings"] != assistantwire.PinnedSkillUnavailable) ||
				(!wantWork && status["persona-work"] != assistantwire.PinnedSkillUnavailable) {
				t.Fatalf("cwd %q: report %v, want settings=%t work=%t", in.Cwd, status, wantSettings, wantWork)
			}
		}
		if strings.Contains(instructions, settingsDescription) != wantSettings || strings.Contains(instructions, workDescription) != wantWork {
			t.Fatalf("prepared instructions, want settings=%t work=%t:\n%s", wantSettings, wantWork, instructions)
		}
	}
	cwd := prepare(map[string]any{"work_guide_md": "# Work guide\n"})
	check(cwd, true, true)
	check(prepare(map[string]any{"settings_v2": false}), false, false)
	check(prepare(map[string]any{"settings_v2": true, "work_guide_md": "# Work guide\n"}), true, true)
}
