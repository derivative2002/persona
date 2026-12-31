package assistant

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/assistant/kbtools"
	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/settings"
)

var agentKnowledgeToolNames = knowledge.AgentToolNames()

// NotesEnabled reports whether dispatched Agents get the owner's working rules; unset is off.
func (v Settings) NotesEnabled() bool { return settings.BoolOn(v.AgentNotesDispatch) }

// Discovery and direct calls both require an open task link.
func (s *Service) agentKnowledgeAllowed(ctx context.Context, machine, session string) bool {
	_, linked := s.taskOf(ctx, s.canonical(machine), session)
	return linked && machine != "" && session != "" && s.knowledge.On(ctx)
}

func (s *Service) agentKnowledgeDestination(ctx context.Context, machine string) bool {
	return s.knowledge.AllowsDestination(ctx, machine, s.machinePending(ctx, machine), s.hello(ctx).Assistant.WorkMachines, s.sameMachine)
}

func (s *Service) withAgentNotes(ctx context.Context, m Device, machineID, cwd, todoID string, hasNamed bool, named []string, resolveNamed func() []string, guestCheck func() (bool, error), allowed bool, prompt string) string {
	todo, _ := s.todoNow(todoID)
	return s.knowledge.AppendDispatchedAgentNotes(ctx, allowed && s.settings(ctx).NotesEnabled(), m, func() (Device, bool) { return s.device(ctx, machineID) }, func(id string) bool { return s.agentKnowledgeDestination(ctx, id) }, func() string { return s.visitorTodo(ctx, todoID) }, guestCheck, cwd, todo.Project, hasNamed, named, resolveNamed, settings.AgentNotesDispatchBudget(s.settings(ctx).AgentNotesDispatchBytes), repoLookup, prompt)
}

func (s *Service) withTodoAgentNotes(ctx context.Context, m Device, machineID, cwd, todoID string, plan *PlanTask, allowed bool, prompt string) string {
	if todo, ok := s.todoNow(todoID); allowed && ok && todo.Origin != "" && todo.DoneAt == nil {
		return s.withAgentNotes(ctx, m, machineID, cwd, todoID, false, nil, func() []string {
			if plan != nil {
				return plan.AgentNotes
			} else if p, i, err := s.findPlanAssignment(ctx, todo, nil); err == nil && p != nil && i >= 0 {
				return p.Tasks[i].AgentNotes
			}
			return nil
		}, func() (bool, error) { _, g, err := s.meetingSession().GuestTools(ctx, todo.Origin); return g, err }, true, prompt)
	}
	return prompt
}

func (s *Service) workerMemoryEnabled(ctx context.Context) bool {
	reader, ok := any(s.ext).(interface{ PrimaryMemoryConfigured() bool })
	return ok && settings.BoolOn(s.settings(ctx).AgentMemorySearch) && reader.PrimaryMemoryConfigured()
}

func (s *Service) agentMemorySearch(machine, session string) knowledge.MemorySearch {
	return kbtools.NewWithSync(kbToolsHost{s}, s.ext, kbtools.WithSessionPlaces(s.memorySessionPlaces), kbtools.WithWorkerCrossProjectSearch(func(ctx context.Context) bool { return settings.BoolOn(s.settings(ctx).AgentMemoryCrossProject) })).WorkerSearch(func(ctx context.Context) (string, string) {
		cfg := s.settings(ctx)
		if !settings.BoolOn(cfg.AgentMemorySearch) || !s.agentKnowledgeDestination(ctx, machine) || !s.canReadPersonalMemory(ctx, machine, session) {
			return "", ""
		}
		t, linked := s.taskOf(ctx, s.canonical(machine), session)
		worker, known := s.origins().Of(ctx, session)
		if !linked || !known || worker.Visitor() ||
			t.DoneAt != nil || t.CancelledAt != nil || t.AgentAborted(s.canonical(machine), session) || t.InboxItem != "" {
			return "", ""
		}
		origin, known := s.origins().Of(ctx, t.Origin)
		owner := !origin.Noted() && t.Origin == cfg.Main || origin.Noted() && !origin.Visitor() && slices.Contains([]string{conversationhistory.OriginUser, conversationhistory.OriginChannel}, origin.Kind())
		if !known || !owner || s.visitorTodo(ctx, t.ID) != "" || s.outwardReader(ctx, machine, t.Origin) {
			return "", ""
		}
		space, known := s.callerSpaceKnown(ctx, machine, session, true)
		source := s.conversationSpaces(ctx, []string{t.Origin})[t.Origin]
		if !known || space != "" || !source.known || source.space != "" {
			return "", ""
		}
		return t.ID, t.Project
	}, s.logf)
}
