package kb

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// dirtyPacedProject puts a dirty project with the given relevance and rewrite history into e's store.
func dirtyPacedProject(t *testing.T, e *Engine, slug string, relevance int, created, rewritten time.Time) {
	t.Helper()
	p := &Project{Slug: slug, Name: "Project " + slug, Kind: "long", Status: "active", Dirty: true,
		Created: created, Updated: created, RewrittenAt: rewritten, Tagging: Tagging{Relevance: relevance}}
	if err := e.Store.putEntity(KindProject, slug, p, &p.Tagging, false); err != nil {
		t.Fatal(err)
	}
}

// A project never rewritten (relevance 0: the first score is written by the rewrite itself) gets its first rewrite
// in bounded time even while higher-relevance projects come due again every cooldown, instead of starving behind
// them forever.
func TestRefreshProjectsNeverRewrittenNotStarved(t *testing.T) {
	for _, maxCalls := range []int{1, 3} {
		t.Run(fmt.Sprintf("max=%d", maxCalls), func(t *testing.T) {
			ctx := context.Background()
			clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
			m := &pacingModel{}
			e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
			every := DefaultPacing().projectEvery
			start := clock.now
			hot := make([]string, maxCalls)
			for i := range maxCalls {
				hot[i] = fmt.Sprintf("high-%d", i)
				dirtyPacedProject(t, e, hot[i], 90-i, start.Add(-30*24*time.Hour), start.Add(-every))
			}
			dirtyPacedProject(t, e, "fresh", 0, start, time.Time{})

			rewrote := false
			for round := range 4 {
				clock.now = start.Add(time.Duration(round) * every)
				e.RefreshProjects(ctx, maxCalls)
				if p := mustProject(t, e, "fresh"); !p.RewrittenAt.IsZero() {
					rewrote = true
					break
				}
				for _, slug := range hot {
					markNews(t, e, slug, fmt.Sprintf("hot update round %d", round))
				}
			}
			if !rewrote {
				t.Fatal("the never-rewritten project starved behind higher-relevance projects")
			}
			if p := mustProject(t, e, "fresh"); p.Dirty {
				t.Fatal("the never-rewritten project was not settled by its first rewrite")
			}
		})
	}
}

// A lower-relevance project does not wait forever behind a higher-relevance one that comes due every cooldown: once it
// has waited past the cooldown by a multiple of it, it is rewritten.
func TestRefreshProjectsLongWaitingNotStarved(t *testing.T) {
	ctx := context.Background()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	every := DefaultPacing().projectEvery
	start := clock.now
	dirtyPacedProject(t, e, "high", 90, start.Add(-30*24*time.Hour), start.Add(-every))
	dirtyPacedProject(t, e, "low", 10, start.Add(-30*24*time.Hour), start.Add(-every))

	rewrote := ""
	for round := range 3 {
		clock.now = start.Add(time.Duration(round) * every)
		e.RefreshProjects(ctx, 1)
		if p := mustProject(t, e, "low"); !p.Dirty {
			rewrote = "low"
			break
		}
		// The high-relevance project gets news and comes due again at every round, as it does in a busy knowledge base.
		markNews(t, e, "high", fmt.Sprintf("hot update round %d", round))
	}
	if rewrote != "low" {
		t.Fatal("the lower-relevance project starved behind the higher-relevance one")
	}
}

// Without starvation, a round still picks the higher-relevance project first, and an explicit refresh still goes
// ahead of everything.
func TestRefreshProjectsKeepsRelevanceOrderAndAskedFirst(t *testing.T) {
	ctx := context.Background()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	now := clock.now
	due := now.Add(-DefaultPacing().projectEvery)
	dirtyPacedProject(t, e, "low", 10, now.Add(-30*24*time.Hour), due)
	dirtyPacedProject(t, e, "high", 90, now.Add(-30*24*time.Hour), due)
	if n := e.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("RefreshProjects = %d, want 1", n)
	}
	if p := mustProject(t, e, "high"); p.Dirty {
		t.Fatal("a higher-relevance project did not go before a lower-relevance one")
	}

	// An explicit refresh goes first even with a starved project waiting.
	dirtyPacedProject(t, e, "never", 0, now.Add(-30*24*time.Hour), time.Time{})
	asked := mustProject(t, e, "low")
	asked.askRewrite()
	if err := e.Store.PutProject(asked); err != nil {
		t.Fatal(err)
	}
	clock.now = now.Add(time.Minute)
	if n := e.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("RefreshProjects = %d, want 1", n)
	}
	if p := mustProject(t, e, "low"); p.Dirty || p.RefreshAsked {
		t.Fatal("the explicit refresh did not go first")
	}
	if p := mustProject(t, e, "never"); !p.Dirty {
		t.Fatal("the never-rewritten project was rewritten before the explicit refresh")
	}
}

// Ties go deterministically by the oldest rewrite and then the slug, so the same set of projects always takes the
// same order.
func TestRefreshProjectsOrderIsDeterministic(t *testing.T) {
	ctx := context.Background()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	now := clock.now
	due := now.Add(-DefaultPacing().projectEvery)
	for _, slug := range []string{"c", "a", "b"} {
		dirtyPacedProject(t, e, slug, 50, now.Add(-30*24*time.Hour), due)
	}
	if n := e.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("RefreshProjects = %d, want 1", n)
	}
	if p := mustProject(t, e, "a"); p.Dirty {
		t.Fatal("ties were not broken by slug")
	}
}

// A project locked as a whole (Locked: true, so applyTags keeps its relevance at 0) still gets rewritten once it has
// waited projectStarveAfter cooldowns, instead of starving behind higher-relevance projects forever.
func TestRefreshProjectsLockedZeroRelevanceNotStarved(t *testing.T) {
	ctx := context.Background()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	every := DefaultPacing().projectEvery
	start := clock.now
	dirtyPacedProject(t, e, "high", 90, start.Add(-30*24*time.Hour), start.Add(-every))
	locked := &Project{Slug: "locked", Name: "Project locked", Kind: "long", Status: "active", Dirty: true,
		Created: start.Add(-30 * 24 * time.Hour), Updated: start.Add(-30 * 24 * time.Hour), RewrittenAt: start.Add(-every),
		Tagging: Tagging{Relevance: 0, Locked: true}}
	if err := e.Store.putEntity(KindProject, "locked", locked, &locked.Tagging, false); err != nil {
		t.Fatal(err)
	}

	rewrote := ""
	for round := range 4 {
		clock.now = start.Add(time.Duration(round) * every)
		e.RefreshProjects(ctx, 1)
		if p := mustProject(t, e, "locked"); !p.Dirty {
			rewrote = "locked"
			if !p.Tagging.Locked || p.Tagging.Relevance != 0 {
				t.Fatalf("the locked project's tagging changed: locked %v, relevance %d", p.Tagging.Locked, p.Tagging.Relevance)
			}
			break
		}
		markNews(t, e, "high", fmt.Sprintf("hot update round %d", round))
	}
	if rewrote != "locked" {
		t.Fatal("the locked zero-relevance project starved behind the higher-relevance one")
	}
}

// With no pacing configured (projectEvery 0), projects are always due, and starvation still counts cooldowns of the
// default projectEvery: a never-rewritten project goes ahead of a higher-relevance one that has only just come due.
func TestRefreshProjectsZeroPacingNotStarved(t *testing.T) {
	ctx := context.Background()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, Pacing{})
	now := clock.now
	dirtyPacedProject(t, e, "high", 90, now.Add(-30*24*time.Hour), now.Add(-defaultProjectEvery))
	dirtyPacedProject(t, e, "never", 0, now.Add(-30*24*time.Hour), time.Time{})
	if n := e.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("RefreshProjects = %d, want 1", n)
	}
	if p := mustProject(t, e, "never"); p.Dirty {
		t.Fatal("with zero pacing the never-rewritten project did not go before the higher-relevance one")
	}
}

// A rewrite time ahead of now (the clock went back) is not a starved project: it does not go ahead of a
// higher-relevance project that has only just come due.
func TestRefreshProjectsFutureRewriteNotStarved(t *testing.T) {
	ctx := context.Background()
	clock := &pacingClock{now: pacingStart().Add(9 * time.Hour)}
	m := &pacingModel{}
	e := pacingEngine(t, t.TempDir(), clock, m, DefaultPacing())
	now := clock.now
	every := DefaultPacing().projectEvery
	dirtyPacedProject(t, e, "low", 10, now.Add(-30*24*time.Hour), now.Add(every))
	dirtyPacedProject(t, e, "high", 90, now.Add(-30*24*time.Hour), now.Add(-every))
	if projectStarved(mustProject(t, e, "low"), now, every) {
		t.Fatal("a project rewritten after now was taken as starved")
	}
	if n := e.RefreshProjects(ctx, 1); n != 1 {
		t.Fatalf("RefreshProjects = %d, want 1", n)
	}
	if p := mustProject(t, e, "high"); p.Dirty {
		t.Fatal("a future rewrite time let the lower-relevance project go ahead of the higher-relevance one")
	}
}
