//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBudgetSettingsDefaultsViewAndValidation(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	ctx := context.Background()
	if s.settings(ctx).ToolStartupBudget() != 20_000 || s.settings(ctx).ToolDiscoveryBudget() != 40_000 ||
		s.settings(ctx).PinnedSkillSummaryBudget() != 8<<10 || s.settings(ctx).PinnedSkillSummaryItemBudget() != 2<<10 {
		t.Fatal("default budget settings changed")
	}
	if s.settings(ctx).SavedToolStartupBudget() != 0 || s.settings(ctx).SavedToolDiscoveryBudget() != 0 ||
		s.settings(ctx).SavedPinnedSkillSummaryBytes() != 0 || s.settings(ctx).SavedPinnedSkillSummaryItemBytes() != 0 {
		t.Fatal("an unset profile must not send saved budgets")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/assistant", nil))
	var view map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || view["tool_startup_budget_bytes"] != float64(20_000) || view["tool_discovery_budget_bytes"] != float64(40_000) ||
		view["pinned_skill_summary_bytes"] != float64(8<<10) || view["pinned_skill_summary_item_bytes"] != float64(2<<10) {
		t.Fatalf("effective defaults in API view: %d %+v", rec.Code, view)
	}
	put := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/v1/assistant", strings.NewReader(body))
		r.Header.Set(assistantwire.ManagerHeader, s.managerIdentity())
		s.ServeHTTP(rec, r)
		return rec
	}
	for _, body := range []string{
		`{"tool_startup_budget_bytes":1023}`, `{"tool_startup_budget_bytes":128001}`, `{"tool_startup_budget_bytes":"20000"}`,
		`{"tool_discovery_budget_bytes":1023}`, `{"tool_discovery_budget_bytes":128001}`,
		`{"pinned_skill_summary_bytes":1023}`, `{"pinned_skill_summary_bytes":32769}`,
		`{"pinned_skill_summary_item_bytes":255}`, `{"pinned_skill_summary_item_bytes":8193}`,
	} {
		if rec := put(body); rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid PUT %s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if rec := put(`{"tool_startup_budget_bytes":12000,"tool_discovery_budget_bytes":30000,"pinned_skill_summary_bytes":12288,"pinned_skill_summary_item_bytes":3072}`); rec.Code != http.StatusOK {
		t.Fatalf("valid PUT: %d %s", rec.Code, rec.Body.String())
	}
	v := s.settings(ctx)
	if v.ToolStartupBudget() != 12_000 || v.ToolDiscoveryBudget() != 30_000 || v.PinnedSkillSummaryBudget() != 12<<10 || v.PinnedSkillSummaryItemBudget() != 3<<10 {
		t.Fatalf("PUT did not persist budgets: %+v", v)
	}
	tool := func(args string) (string, bool) {
		r := s.Tool(ctx, ToolCall{Name: "persona_settings", Arguments: json.RawMessage(args), MachineID: "server", SessionID: "c1"})
		return r.Content[0].Text, r.IsError
	}
	if got, isErr := tool(`{"action":"list"}`); isErr || !strings.Contains(got, "assistant.tool_startup_budget_bytes") || !strings.Contains(got, "assistant.pinned_skill_summary_item_bytes") {
		t.Fatalf("budget keys are not listed: %q", got)
	}
	if got, _ := tool(`{"action":"get","key":"assistant.tool_startup_budget_bytes"}`); got != "12000" {
		t.Fatalf("get startup = %q", got)
	}
	for _, c := range []struct{ key, value string }{
		{"assistant.tool_startup_budget_bytes", "1023"}, {"assistant.tool_startup_budget_bytes", "128001"},
		{"assistant.tool_discovery_budget_bytes", "1023"}, {"assistant.tool_discovery_budget_bytes", "128001"},
		{"assistant.pinned_skill_summary_bytes", "1023"}, {"assistant.pinned_skill_summary_bytes", "32769"},
		{"assistant.pinned_skill_summary_item_bytes", "255"}, {"assistant.pinned_skill_summary_item_bytes", "8193"},
	} {
		if out, isErr := tool(fmt.Sprintf(`{"action":"set","key":%q,"value":%s}`, c.key, c.value)); !isErr || strings.TrimSpace(out) == "" {
			t.Fatalf("invalid %s=%s: %q error=%v", c.key, c.value, out, isErr)
		}
	}
	go func() {
		q, ok := awaitCard(s)
		if !ok {
			return
		}
		allowed := true
		answer, _ := json.Marshal(proto.Resolution{Allow: &allowed})
		if _, err := s.Action(ctx, Action{Op: "answer", InteractionID: q.ID, Answer: answer}); err != nil {
			t.Errorf("approve: %v", err)
		}
	}()
	if out, isErr := tool(`{"action":"set","key":"assistant.tool_startup_budget_bytes","value":16000}`); isErr {
		t.Fatalf("valid settings set: %q", out)
	}
	if got, _ := tool(`{"action":"get","key":"assistant.tool_startup_budget_bytes"}`); got != "16000" {
		t.Fatalf("set value was not persisted: %q", got)
	}
}

func TestBudgetSettingsReachDiscoveryReply(t *testing.T) {
	f := newFakeHub().withMachine()
	rows := []proto.Session{proto.Session{SessionID: "main1", Assistant: true, Title: "Main chat", Status: proto.StatusIdle}}
	f.setSessions("server", rows...)
	d := newFleetDevs()
	d.add("server", "Server")
	d.setSessions("server", rows)
	s := newServiceOnOpts(t, f, &memStore{}, Options{Devices: d})
	setSettings(t, s, func(v *Settings) {
		v.MachineID, v.Main = "server", "main1"
		v.ToolSurface = assistantwire.ToolSurfaceCompact
	})
	discover := func() assistantwire.MCPToolsReply {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"assistant": true, "session_id": "main1", "with_sota_surface": true, "with_sota_surface_scene": true})
		res, handled, err := s.NodeRequest(t.Context(), "server", assistantwire.NodeMCPTools, raw)
		if err != nil || !handled {
			t.Fatalf("discovery handled=%t: %v", handled, err)
		}
		b, _ := json.Marshal(res)
		var out assistantwire.MCPToolsReply
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		if !out.SOTASurface {
			t.Fatalf("compact surface not engaged: %+v", out)
		}
		return out
	}
	// Unset: no budget fields travel, so the MCP process keeps today's defaults.
	if reply := discover(); reply.SOTABudgets != nil {
		t.Fatalf("unset profile sent budgets: %+v", reply.SOTABudgets)
	}
	setSettings(t, s, func(v *Settings) {
		v.ToolStartupBudgetBytes = ptr(12_000)
		v.ToolDiscoveryBudgetBytes = ptr(30_000)
		v.PinnedSkillSummaryBytes = ptr(12 << 10)
		v.PinnedSkillSummaryItemBytes = ptr(3 << 10)
	})
	reply := discover()
	if reply.SOTABudgets == nil || reply.SOTABudgets.StartupBytes != 12_000 || reply.SOTABudgets.DiscoveryBytes != 30_000 {
		t.Fatalf("saved tool budgets not sent: %+v", reply.SOTABudgets)
	}
	// Without saved budgets the pinned skill selection stays zero, so the node keeps today's 8 KiB and 2 KiB.
	setSettings(t, s, func(v *Settings) {
		v.PinnedSkillSummaryBytes = nil
		v.PinnedSkillSummaryItemBytes = nil
	})
	if pins := s.fleet.telemetry.PinnedSkills(t.Context(), false, "en"); pins.LimitBytes != 0 || pins.ItemLimitBytes != 0 {
		t.Fatalf("clearing skill budgets still sent them: %+v", pins)
	}
	tooltelemetryWiring := s.settings(t.Context()).SavedPinnedSkillSummaryBytes()
	if tooltelemetryWiring != 0 {
		t.Fatalf("cleared skill budget still saved: %d", tooltelemetryWiring)
	}
	// load_all_tools=true: the compact surface stays off and no budgets travel.
	setSettings(t, s, func(v *Settings) { v.LoadAllTools = ptr(true) })
	if s.sotaToolSurfaceOn(t.Context()) {
		t.Fatal("load_all_tools must pause the compact surface")
	}
	raw, _ := json.Marshal(map[string]any{"assistant": true, "session_id": "main1", "with_sota_surface": true, "with_sota_surface_scene": true})
	res, _, err := s.NodeRequest(t.Context(), "server", assistantwire.NodeMCPTools, raw)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	var legacy assistantwire.MCPToolsReply
	if err := json.Unmarshal(b, &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.SOTASurface || legacy.SOTABudgets != nil {
		t.Fatalf("load_all_tools reply changed: surface=%t budgets=%+v", legacy.SOTASurface, legacy.SOTABudgets)
	}
}
