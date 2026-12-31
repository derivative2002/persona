package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings/featurechoice/choicetest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type roleNotesHub struct {
	*roleBoundaryHub
	gitOrigin string
}

func (h *roleNotesHub) Hello(ctx context.Context) (assistant.Hello, error) {
	hello, err := h.roleBoundaryHub.Hello(ctx)
	hello.KB = &assistantwire.KBSettings{}
	hello.Locale = "en"
	return hello, err
}

func (h *roleNotesHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	if p.Method == proto.MethodGitStatus {
		return json.Marshal(proto.RepositoryIdentity{IsRepo: true, Origin: h.gitOrigin})
	}
	return h.roleBoundaryHub.DeviceCall(ctx, p)
}

func seedIntegrationAgentNotes(t *testing.T, archive string) {
	t.Helper()
	for name, text := range map[string]string{
		"projects/shared": "---\nagent_notes: {always: true}\n---\n# Shared\nAlways follow verification checklist.",
		"projects/widget": "---\nagent_notes: {repos: [example/widget]}\n---\n# Widget\nRun repository build checks.",
		"topics/named":    "# Named\nFollow named release rules.",
		"topics/other":    "# Other\nIndex-only content.",
	} {
		dir := filepath.Join(archive, filepath.FromSlash(name))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "agent-notes.md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func assertNotesBlock(t *testing.T, label, prompt string, wantPresent bool) {
	t.Helper()
	if !wantPresent {
		if strings.Contains(prompt, "<persona-agent-notes>") {
			t.Fatalf("%s unexpectedly contained <persona-agent-notes>:\n%s", label, prompt)
		}
		return
	}
	if strings.Count(prompt, "<persona-agent-notes>") != 1 {
		t.Fatalf("%s expected exactly one <persona-agent-notes> block, got %d:\n%s", label, strings.Count(prompt, "<persona-agent-notes>"), prompt)
	}
	_, block, ok := strings.Cut(prompt, "<persona-agent-notes>")
	block, _, closed := strings.Cut(block, "</persona-agent-notes>")
	if !ok || !closed {
		t.Fatalf("%s has unclosed <persona-agent-notes> block:\n%s", label, prompt)
	}
	for _, want := range []string{
		"Always follow verification checklist.",
		"Run repository build checks.",
		"Follow named release rules.",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("%s missing expected note %q in block:\n%s", label, want, block)
		}
	}
	if strings.Contains(block, "Index-only content.") {
		t.Fatalf("%s unexpectedly included index-only body:\n%s", label, block)
	}
}

func newRoleNotesService(t *testing.T, notesEnabled, withDevices bool) (*assistant.Service, *roleNotesHub) {
	t.Helper()
	ctx := context.Background()
	archive := t.TempDir()
	seedIntegrationAgentNotes(t, archive)
	base := &roleBoundaryHub{boundaryCapable: true, startCh: make(chan struct{}, 8)}
	base.setSessions([]proto.Session{
		{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
	})
	hub := &roleNotesHub{roleBoundaryHub: base, gitOrigin: "github.com/example/widget"}
	mem := &platformtest.MemStore{}
	on := true
	if err := mem.PutSetting(ctx, "assistant", assistant.Settings{
		MachineID: "server", Main: "conv1", Features: choicetest.Trial("collaboration_roles", on),
		Prompt: standardPrompt(), AgentNotesDispatch: &notesEnabled,
	}); err != nil {
		t.Fatal(err)
	}
	roles := map[string]assistantwire.ModelTier{
		"codeinsight": {Launcher: "claude", DisplayName: "Code Insight"},
		"dev":         {Launcher: "isoline-claude", DisplayName: "Developer"},
		"review":      {Launcher: "claude", DisplayName: "Reviewer"},
	}
	if err := mem.PutSetting(ctx, models.ModelProfilesKey, models.ModelProfiles{
		Revision: 1, Profiles: []assistantwire.ModelProfile{{ID: "test", Name: "Test", Tiers: roles}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mem.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "test"}); err != nil {
		t.Fatal(err)
	}
	st := newRoleBoundaryStore(mem)
	opts := assistant.Options{
		Hub: hub, Store: func() assistant.Store { return st },
		Logf: func(string, ...any) {}, Modules: kernel.Builtin(), ID: "assistant",
		KB: &knowledge.Options{Dir: archive},
	}
	if withDevices {
		opts.Devices = devices.New(devices.Options{})
	}
	svc := assistant.New(opts)
	put := httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(`{"collaboration_roles":true}`))
	put.Header.Set(assistantwire.ManagerHeader, "assistant")
	put.Header.Set(assistantwire.RoleHeader, "full")
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, put)
	if w.Code != http.StatusOK {
		t.Fatalf("enable collaboration roles: %d %s", w.Code, w.Body.String())
	}
	return svc, hub
}

func firstTodoID(t *testing.T, svc *assistant.Service) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/todos", nil)
	req.Header.Set(assistantwire.ManagerHeader, "assistant")
	req.Header.Set(assistantwire.RoleHeader, "full")
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos = %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Todos []struct {
			ID string `json:"id"`
		} `json:"todos"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Todos) == 0 {
		t.Fatalf("expected at least 1 todo, got %s (%v)", w.Body.String(), err)
	}
	return body.Todos[0].ID
}

func TestRolePipelineWorkersReceiveAgentNotes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{
		{name: "enabled", enabled: true},
		{name: "disabled", enabled: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			svc, hub := newRoleNotesService(t, tc.enabled, true)

			args, _ := json.Marshal(map[string]any{"tasks": []map[string]any{{
				"title": "Pipeline notes task", "readonly": false, "role": "worker",
				"machine": "box", "cwd": "/code/app", "workspace": "none", "permission": "bypassPermissions",
				"why": "box has the repo", "user_requested": true,
				"prompt":      "Investigate, implement and review.",
				"goal":        "Ship verified patch",
				"done_when":   []string{"Tests pass"},
				"agent_notes": []string{"named"},
				"role_pipeline": map[string]any{
					"enabled": true,
					"stages": []map[string]any{
						{"role": "@codeinsight", "prompt": "Investigate.", "readonly": true},
						{"role": "@dev", "prompt": "Implement."},
						{"role": "@review", "prompt": "Review.", "readonly": true},
					},
				},
			}}})
			res := svc.Tool(ctx, assistant.ToolCall{
				Name: "task_plan", MachineID: "server", SessionID: "conv1", Arguments: args,
			})
			if res.IsError {
				t.Fatalf("task_plan failed: %s", toolResultText(res))
			}
			planID := rpPlanIDRe.FindString(toolResultText(res))
			if planID == "" {
				t.Fatalf("missing plan id: %s", toolResultText(res))
			}
			startReq := httptest.NewRequest(http.MethodPost, "/api/v1/task-plans/"+planID+"/start", strings.NewReader(`{}`))
			startReq.Header.Set(assistantwire.ManagerHeader, "assistant")
			startReq.Header.Set(assistantwire.RoleHeader, "full")
			svc.ServeHTTP(httptest.NewRecorder(), startReq)

			hub.waitStarts(t, 1)
			waitLinkedSession(t, svc, hub.roleBoundaryHub, "rp-sess-1")
			assertNotesBlock(t, "stage 0", hub.startAt(0)["prompt"].(string), tc.enabled)

			// Stage 0 -> Stage 1 (writable @dev via startRoleWorker with confirmed != nil).
			report0, _ := json.Marshal(map[string]any{
				"kind": "done", "text": "Investigated.", "artifact_ref": "notes.md", "findings": []string{},
			})
			req0, _ := json.Marshal(map[string]any{
				"session_id": "rp-sess-1", "name": "report_to_supervisor", "args": json.RawMessage(report0), "assistant": false,
			})
			if out, handled, err := svc.NodeRequest(ctx, "box", "mcp.call", req0); err != nil || !handled || out.(proto.ToolResult).IsError {
				t.Fatalf("stage 0 report failed: handled=%t err=%v out=%#v", handled, err, out)
			}
			hub.waitStarts(t, 2)
			waitLinkedSession(t, svc, hub.roleBoundaryHub, "rp-sess-2")
			assertNotesBlock(t, "stage 1 (startRoleWorker confirmed)", hub.startAt(1)["prompt"].(string), tc.enabled)

			// Stage 1 -> Stage 2 (read-only @review via startRoleWorker with confirmed == nil).
			head := strings.Repeat("b", 40)
			report1, _ := json.Marshal(map[string]any{
				"kind": "done", "text": "Implemented.", "head": head, "findings": []string{},
			})
			req1, _ := json.Marshal(map[string]any{
				"session_id": "rp-sess-2", "name": "report_to_supervisor", "args": json.RawMessage(report1), "assistant": false,
			})
			if out, handled, err := svc.NodeRequest(ctx, "box", "mcp.call", req1); err != nil || !handled || out.(proto.ToolResult).IsError {
				t.Fatalf("stage 1 report failed: handled=%t err=%v out=%#v", handled, err, out)
			}
			hub.waitStarts(t, 3)
			waitLinkedSession(t, svc, hub.roleBoundaryHub, "rp-sess-3")
			assertNotesBlock(t, "stage 2 (startRoleWorker readonly)", hub.startAt(2)["prompt"].(string), tc.enabled)

			// Mark Stage 1 worker offline so rework must launch a fresh worker via startRoleWorker.
			hub.roleTestHub.mu.Lock()
			for i := range hub.roleTestHub.sessions {
				if hub.roleTestHub.sessions[i].SessionID == "rp-sess-2" {
					hub.roleTestHub.sessions[i].Status = proto.StatusOffline
				}
			}
			hub.roleTestHub.mu.Unlock()

			// Stage 2 requests rework -> fresh Stage 1 rework worker via startRoleWorker.
			report2, _ := json.Marshal(map[string]any{
				"kind": "done", "text": "Needs rework.", "head": head, "verdict": "changes", "evidence": []string{"Missing edge test"}, "findings": []any{},
			})
			req2, _ := json.Marshal(map[string]any{
				"session_id": "rp-sess-3", "name": "report_to_supervisor", "args": json.RawMessage(report2), "assistant": false,
			})
			if out, handled, err := svc.NodeRequest(ctx, "box", "mcp.call", req2); err != nil || !handled || out.(proto.ToolResult).IsError {
				t.Fatalf("stage 2 rework report failed: handled=%t err=%v out=%#v", handled, err, out)
			}
			hub.waitStarts(t, 4)
			assertNotesBlock(t, "rework round (startRoleWorker)", hub.startAt(3)["prompt"].(string), tc.enabled)
		})
	}
}

func TestTaskSuccessorReceivesAgentNotes(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{
		{name: "enabled", enabled: true},
		{name: "disabled", enabled: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			svc, hub := newRoleNotesService(t, tc.enabled, false)

			args, _ := json.Marshal(map[string]any{"tasks": []map[string]any{{
				"title": "Successor notes task", "readonly": true, "role": "worker",
				"machine": "box", "cwd": "/code/app", "workspace": "none",
				"why": "box has the repo", "user_requested": true,
				"prompt":      "Inspect the build logs.",
				"goal":        "Identify build failure",
				"done_when":   []string{"Root cause documented"},
				"agent_notes": []string{"named"},
			}}})
			res := svc.Tool(ctx, assistant.ToolCall{
				Name: "task_plan", MachineID: "server", SessionID: "conv1", Arguments: args,
			})
			if res.IsError {
				t.Fatalf("task_plan failed: %s", toolResultText(res))
			}
			if planID := rpPlanIDRe.FindString(toolResultText(res)); planID != "" {
				startReq := httptest.NewRequest(http.MethodPost, "/api/v1/task-plans/"+planID+"/start", strings.NewReader(`{}`))
				startReq.Header.Set(assistantwire.ManagerHeader, "assistant")
				startReq.Header.Set(assistantwire.RoleHeader, "full")
				svc.ServeHTTP(httptest.NewRecorder(), startReq)
			}
			hub.waitStarts(t, 1)
			waitLinkedSession(t, svc, hub.roleBoundaryHub, "rp-sess-1")
			assertNotesBlock(t, "initial worker", hub.startAt(0)["prompt"].(string), tc.enabled)

			// Mark the first worker stopped with a retryable turn error so POST /api/v1/todos/{id}/retry calls startTaskSuccessor.
			hub.roleTestHub.mu.Lock()
			for i := range hub.roleTestHub.sessions {
				if hub.roleTestHub.sessions[i].SessionID == "rp-sess-1" {
					hub.roleTestHub.sessions[i].Status = proto.StatusOffline
					hub.roleTestHub.sessions[i].TurnError = "connection reset"
				}
			}
			hub.roleTestHub.mu.Unlock()

			todoID := firstTodoID(t, svc)
			retryReq := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+todoID+"/retry", strings.NewReader(`{}`))
			retryReq.Header.Set(assistantwire.ManagerHeader, "assistant")
			retryReq.Header.Set(assistantwire.RoleHeader, "full")
			rw := httptest.NewRecorder()
			svc.ServeHTTP(rw, retryReq)
			if rw.Code != http.StatusOK {
				t.Fatalf("POST /api/v1/todos/%s/retry = %d: %s", todoID, rw.Code, rw.Body.String())
			}
			if hub.startCount() < 2 {
				t.Fatalf("retry returned 200 without starting successor (starts=%d): %s", hub.startCount(), rw.Body.String())
			}
			assertNotesBlock(t, "task successor (startTaskSuccessor)", hub.startAt(1)["prompt"].(string), tc.enabled)
		})
	}
}
