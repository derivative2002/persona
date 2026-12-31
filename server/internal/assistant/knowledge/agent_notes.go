package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/agentprompt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// AgentToolNames returns the knowledge tools exposed to linked worker Agents.
func AgentToolNames() []string {
	return []string{assistantwire.KBAgentSearch, assistantwire.KBAgentRead}
}

// IsPrivateTool reports whether name is a knowledge tool that guest sessions must never see or call.
func IsPrivateTool(name string) bool {
	return IsFolderTool(name) || slices.Contains(AgentToolNames(), name)
}

// AllowsDestination reports whether machine may receive owner knowledge rules and searches.
func (c *Component) AllowsDestination(ctx context.Context, machine string, pending bool, workMachines []string, same func(string, string) bool) bool {
	return machine != "" && c.On(ctx) && !pending && !slices.ContainsFunc(workMachines, func(work string) bool { return same(machine, work) })
}

// AppendDispatchedAgentNotes resolves optional device/named inputs, applies caller guest/visitor
// and destination checks, and appends matching agent-notes when enabled.
func (c *Component) AppendDispatchedAgentNotes(
	ctx context.Context,
	enabled bool,
	m assistantwire.Device,
	resolveDevice func() (assistantwire.Device, bool),
	destination func(string) bool,
	visitor func() string,
	guestCheck func() (bool, error),
	cwd, project string,
	hasNamed bool,
	named []string,
	resolveNamed func() []string,
	budget int,
	lookup time.Duration,
	prompt string,
) string {
	if !enabled || (visitor != nil && visitor() != "") {
		return prompt
	}
	if guestCheck != nil {
		if guest, err := guestCheck(); err != nil || guest {
			return prompt
		}
	}
	if m.ID == "" && resolveDevice != nil {
		if resolved, ok := resolveDevice(); ok {
			m = resolved
		}
	}
	if !destination(m.ID) {
		return prompt
	}
	if !hasNamed && resolveNamed != nil {
		named = resolveNamed()
	}
	return c.AppendAgentNotes(ctx, m, cwd, project, named, budget, lookup, prompt)
}

func (c *Component) AppendAgentNotes(ctx context.Context, m assistantwire.Device, cwd, project string, named []string, budget int, lookup time.Duration, prompt string) string {
	var repo proto.RepositoryIdentity
	if cwd != "" {
		probe, cancel := context.WithTimeout(ctx, lookup)
		if err := c.host.Call(probe, m.ID, proto.MethodGitStatus, proto.GitIdentityParams{Cwd: cwd, IdentityOnly: true}, &repo); err != nil || !repo.IsRepo {
			repo.Origin = ""
		}
		cancel()
	}
	full, index, omitted := kb.AgentNotesForDispatch(ctx, c.Dir(), repo.Origin, cwd, m.Home, m.HomeReal, project, named, budget)
	if len(full)+len(index) == 0 {
		return prompt
	}
	return agentprompt.AppendSection(prompt, prompts.RenderAgentNotesDispatch(prompts.AgentNotesDispatch{
		Lang: string(c.host.Lang(ctx)), Full: full, Index: index, Omitted: omitted,
	}))
}

// WorkerLookup describes optional search results and only advertises a note the read tool accepts.
func (c *Component) WorkerLookup(project string, memory, background bool) prompts.WorkerLookup {
	lookup := prompts.WorkerLookup{Memory: memory, Background: background}
	if project != "" {
		path := kb.KindProject + "/" + project + "/agent-notes.md"
		if _, err := kb.ReadAgentNote(c.Dir(), path); err == nil {
			lookup.NotePath = path
		}
	}
	return lookup
}

type MemorySearch func(context.Context, string) ([]assistantwire.KBAgentMatch, string, bool)

func (c *Component) AgentKnowledgeCall(ctx context.Context, name string, args json.RawMessage, typed, backgroundOn bool, memory MemorySearch) proto.ToolResult {
	if name == assistantwire.KBAgentSearch {
		var a struct {
			Query string `json:"query"`
			Scope string `json:"scope"`
		}
		decoder := json.NewDecoder(bytes.NewReader(args))
		if memory != nil {
			decoder.DisallowUnknownFields()
		}
		if !json.Valid(args) || decoder.Decode(&a) != nil || strings.TrimSpace(a.Query) == "" {
			return proto.TextResult("invalid knowledge search arguments", true)
		}
		paths, truncated := []string{}, false
		if memory == nil || a.Scope != "memory" {
			var err error
			paths, truncated, err = kb.SearchAgentNotes(ctx, c.Dir(), a.Scope, a.Query)
			if err != nil {
				return proto.TextResult(err.Error(), true)
			}
		}
		result := struct {
			Paths        []string                      `json:"paths"`
			Truncated    bool                          `json:"truncated"`
			MemoryStatus string                        `json:"memory_status,omitempty"`
			Results      *[]assistantwire.KBAgentMatch `json:"results,omitempty"`
		}{Paths: paths, Truncated: truncated}
		var facts []assistantwire.KBAgentMatch
		if memory != nil && (a.Scope == "" || a.Scope == "memory") {
			var limited bool
			facts, result.MemoryStatus, limited = memory(ctx, a.Query)
			if result.MemoryStatus == "unavailable" {
				return proto.TextResult(kb.ErrSearchIncomplete.Error(), true)
			}
			result.Truncated = result.Truncated || limited
		}
		if typed || len(facts) > 0 {
			rows := make([]assistantwire.KBAgentMatch, 0, len(paths))
			for _, path := range paths {
				rows = append(rows, assistantwire.KBAgentMatch{Path: path, Kind: "rule"})
			}
			rows = append(rows, facts...)
			if typed && backgroundOn && a.Scope != "memory" {
				background, limited, scanErr := kb.SearchAgentBackground(ctx, c.Dir(), a.Scope, a.Query)
				if scanErr != nil {
					return proto.TextResult(kb.ErrSearchIncomplete.Error(), true)
				}
				result.Truncated = result.Truncated || limited
				note := prompts.RenderAgentBackgroundNotice(string(c.host.Lang(ctx)))
				for _, entry := range background {
					rows = append(rows, assistantwire.KBAgentMatch{Path: entry.Path, Kind: "background", Text: entry.Text, UpdatedAt: assistantwire.OptionalTimeOf(entry.UpdatedAt), Note: note})
				}
			}
			result.Results = &rows
		}
		if ctx.Err() != nil {
			return proto.TextResult(kb.ErrSearchIncomplete.Error(), true)
		}
		raw, err := json.Marshal(result)
		if err != nil {
			return proto.TextResult("knowledge search unavailable", true)
		}
		return proto.TextResult(string(raw), false)
	}
	var a struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return proto.TextResult("invalid knowledge read arguments", true)
	}
	note, err := kb.ReadAgentNote(c.Dir(), a.Path)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	return proto.TextResult(note, false)
}
