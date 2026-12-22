package kb

// Transfers between two topics (whole-topic merges the user confirms, and points moved to another topic) span two
// topic directories. The private log keeps only what moved, not a copy of either topic: the moved points and
// candidates, and, for a merge, what recreates the removed source. Applying and undoing check each moved item by its
// content, so ordinary additions to either topic in between never stop them, and an item changed since stays where it
// is and is named. Forgetting a chat or a project takes its words out of the journal too (scrubTransfer).

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

const (
	transferMerge = "merge"
	transferMove  = "move"
)

// errTransferGone: the topic a transfer writes to is gone or made again, so it cannot be finished; the log settles
// the batch instead of keeping it applying.
var errTransferGone = errors.New("kb: transfer topic is gone")

// topicImage is a topic as a plan reads it: its metadata and its points file.
type topicImage struct {
	Meta Topic
	File topicFile
}

// transferPoint is one point that moved: its id at the destination (ID), the id it had at the source (From), where
// it sat at the source (Index), what was written at the destination (Point), and what it was at the source (Back).
type transferPoint struct {
	ID    string     `json:"id"`
	From  string     `json:"from"`
	Index int        `json:"index,omitempty"`
	Point TopicPoint `json:"point"`
	Back  TopicPoint `json:"back"`
}

// transferPending is one candidate that moved, and where it sat at the source.
type transferPending struct {
	Index int        `json:"index,omitempty"`
	Point TopicPoint `json:"point"`
}

// transferChild is a subtopic of the source a merge put under the destination.
type transferChild struct {
	Slug    string    `json:"slug"`
	Created time.Time `json:"created,omitzero"`
	Before  string    `json:"before"`
	After   string    `json:"after"`
}

// topicTransfer is what a batch moved. Everything kept here is what moved; the topics' unrelated content is never
// copied into the log.
type topicTransfer struct {
	Kind          string    `json:"kind"`
	Source        string    `json:"source"`
	Target        string    `json:"target"`
	SourceCreated time.Time `json:"source_created,omitzero"`
	TargetCreated time.Time `json:"target_created,omitzero"`
	Points        []transferPoint   `json:"points,omitempty"`
	Pending       []transferPending `json:"pending,omitempty"`
	// Merge only: the source's metadata, to recreate it on undo.
	SourceMeta *Topic `json:"source_meta,omitempty"`
	// Merge only: what the merge added to the destination's metadata, so an undo takes back only that.
	AddedAliases    []string   `json:"added_aliases,omitempty"`
	AddedPinned     string     `json:"added_pinned,omitempty"`
	AddedCategories []string   `json:"added_categories,omitempty"`
	ParentBefore    string     `json:"parent_before,omitempty"`
	ParentAfter     string     `json:"parent_after,omitempty"`
	Children        []transferChild `json:"children,omitempty"`
	Reversing       bool       `json:"-"`
}

func (s *Store) transferImage(slug string) (topicImage, error) {
	t, ok := s.Topic(slug)
	if !ok || t.Slug != slug {
		return topicImage{}, ErrNotFound
	}
	f, err := s.topicFile(slug)
	if err != nil {
		return topicImage{}, err
	}
	if len(f.Points) != t.Points {
		return topicImage{}, ErrConflict
	}
	return topicImage{*t, f}, nil
}

func (i topicImage) fingerprint() string { return organizeFingerprint(&i.Meta, i.File.Points) }

func (i *topicImage) recount(now time.Time) {
	t := &i.Meta
	t.Points = len(i.File.Points)
	t.Projects, t.Chats = topicLinks(i.File.Points)
	t.Updated = now
	t.Waiting = len(i.File.Pending)
	t.Dirty = t.Waiting > 0
	if !t.Dirty {
		t.WaitingSince = time.Time{}
	} else if t.WaitingSince.IsZero() {
		t.WaitingSince = now
	}
}

func clonePoint(p TopicPoint) TopicPoint {
	out := p
	out.Path = slices.Clone(p.Path)
	out.Sources = slices.Clone(p.Sources)
	return out
}

// freshPointID is a point id nothing in used holds.
func freshPointID(next *int, used map[string]bool) string {
	if *next < 1 {
		*next = 1
	}
	for {
		id := fmt.Sprintf("p%d", *next)
		*next++
		if !used[id] {
			used[id] = true
			return id
		}
	}
}

// writeImage writes a topic image straight: its points file, its summary and its metadata. Callers hold topicMu.
func (s *Store) writeImage(slug string, t *Topic, f topicFile, now time.Time) error {
	if f.Points == nil {
		f.Points = []TopicPoint{}
	}
	if err := writeJSON(s.path(KindTopic, slug, topicPointsFile), f); err != nil {
		return err
	}
	if err := s.writeTopicSummary(t, f.Points); err != nil {
		return err
	}
	return writeJSON(s.entityPath(KindTopic, slug), t)
}

func pointSourceGone(src TopicSource, chats, projects []string) bool {
	return src.Kind == KindChat && slices.Contains(chats, src.ID) || src.Kind == KindProject && slices.Contains(projects, src.ID)
}

func stripPointSources(p TopicPoint, chats, projects []string) (TopicPoint, bool) {
	kept := slices.DeleteFunc(slices.Clone(p.Sources), func(src TopicSource) bool { return pointSourceGone(src, chats, projects) })
	if len(kept) == len(p.Sources) {
		return p, false
	}
	p.Sources = kept
	return p, true
}

// scrubTransfer takes forgotten sources out of the journal: points and candidates keep only their other sources and
// go when none is left, so an undo can never bring forgotten words back. It reports whether it changed anything.
func scrubTransfer(p *topicTransfer, chats, projects []string) bool {
	if p == nil || len(chats)+len(projects) == 0 {
		return false
	}
	changed := false
	var points []transferPoint
	for _, it := range p.Points {
		var a, b bool
		it.Point, a = stripPointSources(it.Point, chats, projects)
		it.Back, b = stripPointSources(it.Back, chats, projects)
		if a || b {
			changed = true
		}
		if len(it.Point.Sources) > 0 && len(it.Back.Sources) > 0 {
			points = append(points, it)
		}
	}
	if len(points) != len(p.Points) {
		p.Points = points
	}
	var pending []transferPending
	for _, it := range p.Pending {
		pt, ch := stripPointSources(it.Point, chats, projects)
		if ch {
			changed = true
		}
		if len(pt.Sources) > 0 {
			it.Point = pt
			pending = append(pending, it)
		}
	}
	if len(pending) != len(p.Pending) {
		p.Pending = pending
	}
	if m := p.SourceMeta; m != nil {
		chatsN, projectsN := slices.Clone(m.Chats), slices.Clone(m.Projects)
		m.Chats = slices.DeleteFunc(m.Chats, func(v string) bool { return slices.Contains(chats, v) })
		m.Projects = slices.DeleteFunc(m.Projects, func(v string) bool { return slices.Contains(projects, v) })
		if len(chatsN) != len(m.Chats) || len(projectsN) != len(m.Projects) {
			changed = true
		}
	}
	return changed
}

// scrubLogTransfers scrubs every transfer in the log. Callers hold topicMu.
func (e *Engine) scrubLogTransfers(chats, projects []string) error {
	l, err := e.readOrganizeLog()
	if err != nil {
		return err
	}
	changed := false
	for i := range l.Batches {
		if scrubTransfer(l.Batches[i].Transfer, chats, projects) {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if l.Batches == nil {
		l.Batches = []organizeBatch{}
	}
	return writeJSON(e.Store.organizePath(), l)
}

// pointFingerprint is a point's content as a moved item is checked against: its kind and text (an id remap or a
// subtopic path does not make it another point).
func pointContentFingerprint(p TopicPoint) string {
	return fingerprintOf(struct {
		Kind string `json:"k"`
		Text string `json:"t"`
	}{p.Kind, p.Text})
}

func sortedIndexed[T any](items []T, index func(T) int) []T {
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b T) int { return index(a) - index(b) })
	return out
}

// insertAt places p back at its original index in points, or at the end when that index is past the list now.
func insertAt(points []TopicPoint, p TopicPoint, idx int) []TopicPoint {
	if idx < 0 {
		idx = 0
	}
	if idx > len(points) {
		idx = len(points)
	}
	points = append(points, TopicPoint{})
	copy(points[idx+1:], points[idx:])
	points[idx] = p
	return points
}

// buildMergePlan plans merging src into dst: every point and candidate of the source moves, the source's name and
// aliases join the destination's aliases, its links and confirmed facts are added, its subtopics move under the
// destination, and the source is removed.
func buildMergePlan(src, dst topicImage, all []*Topic, now time.Time) *topicTransfer {
	p := &topicTransfer{Kind: transferMerge, Source: src.Meta.Slug, Target: dst.Meta.Slug,
		SourceCreated: src.Meta.Created.UTC(), TargetCreated: dst.Meta.Created.UTC()}
	used := map[string]bool{}
	next := max(dst.File.Next, 1)
	for _, pt := range dst.File.Points {
		used[pt.ID] = true
		var n int
		if _, err := fmt.Sscanf(pt.ID, "p%d", &n); err == nil {
			next = max(next, n+1)
		}
	}
	for i, pt := range src.File.Points {
		back := pt
		pt = clonePoint(pt)
		if used[pt.ID] || pt.ID == "" {
			pt.ID = freshPointID(&next, used)
		} else {
			used[pt.ID] = true
		}
		p.Points = append(p.Points, transferPoint{ID: pt.ID, From: back.ID, Index: i, Point: pt, Back: back})
	}
	for i, pt := range src.File.Pending {
		p.Pending = append(p.Pending, transferPending{Index: i, Point: pt})
	}
	meta := src.Meta
	p.SourceMeta = &meta
	dstAliases := map[string]bool{}
	for _, a := range dst.Meta.Aliases {
		dstAliases[a] = true
	}
	for _, a := range append([]string{src.Meta.Name}, src.Meta.Aliases...) {
		if a != "" && !dstAliases[a] {
			dstAliases[a] = true
			p.AddedAliases = append(p.AddedAliases, a)
		}
	}
	if src.Meta.Pinned != "" {
		if dst.Meta.Pinned == "" {
			p.AddedPinned = src.Meta.Pinned
		} else {
			p.AddedPinned = "\n" + src.Meta.Pinned
		}
	}
	had := map[string]bool{}
	for _, c := range dst.Meta.SensitiveCategories {
		had[c] = true
	}
	for _, c := range mergeSensitiveCategories(dst.Meta.SensitiveCategories, src.Meta.SensitiveCategories) {
		if !had[c] {
			had[c] = true
			p.AddedCategories = append(p.AddedCategories, c)
		}
	}
	parents := TopicParents(all)
	if closesCycle(src.Meta.Slug, dst.Meta.Slug, parents) { // the destination would sit under itself: keep the source's parent
		p.ParentBefore, p.ParentAfter = dst.Meta.Parent, src.Meta.Parent
	}
	for _, child := range all {
		if child.Parent == src.Meta.Slug && child.Slug != dst.Meta.Slug {
			p.Children = append(p.Children, transferChild{Slug: child.Slug, Created: child.Created.UTC(), Before: src.Meta.Slug, After: dst.Meta.Slug})
		}
	}
	_ = now
	return p
}

// buildMovePlan plans moving the named points of src to dst under path.
func buildMovePlan(src, dst topicImage, ids []TopicPointID, path []string) (*topicTransfer, []TopicPoint, bool) {
	want := map[string]bool{}
	for _, id := range ids {
		want[string(id)] = true
	}
	p := &topicTransfer{Kind: transferMove, Source: src.Meta.Slug, Target: dst.Meta.Slug,
		SourceCreated: src.Meta.Created.UTC(), TargetCreated: dst.Meta.Created.UTC()}
	used := map[string]bool{}
	next := max(dst.File.Next, 1)
	for _, pt := range dst.File.Points {
		used[pt.ID] = true
	}
	var moved []TopicPoint
	for i, pt := range src.File.Points {
		if !want[pt.ID] {
			continue
		}
		delete(want, pt.ID)
		back := pt
		pt = clonePoint(pt)
		pt.Path = slices.Clone(path)
		if used[pt.ID] || pt.ID == "" {
			pt.ID = freshPointID(&next, used)
		} else {
			used[pt.ID] = true
		}
		moved = append(moved, pt)
		p.Points = append(p.Points, transferPoint{ID: pt.ID, From: back.ID, Index: i, Point: pt, Back: back})
	}
	if len(want) > 0 || len(moved) == 0 {
		return nil, nil, false
	}
	return p, moved, true
}

// writeTargetAdds writes the destination of a transfer: the moved points and candidates not there yet, the merge's
// metadata additions, and its subtopics. It reports whether the destination changed. Callers hold topicMu.
func (e *Engine) writeTargetAdds(p *topicTransfer, now time.Time) (bool, error) {
	s := e.Store
	dst, ok := s.Topic(p.Target)
	if !ok || !dst.Created.UTC().Equal(p.TargetCreated) {
		return false, errTransferGone
	}
	df, err := s.topicFile(p.Target)
	if err != nil {
		return false, err
	}
	changed := false
	used := map[string]bool{}
	next := max(df.Next, 1)
	for _, pt := range df.Points {
		used[pt.ID] = true
		var n int
		if _, err := fmt.Sscanf(pt.ID, "p%d", &n); err == nil {
			next = max(next, n+1)
		}
	}
	for i := range p.Points {
		it := &p.Points[i]
		if j := slices.IndexFunc(df.Points, func(v TopicPoint) bool { return v.ID == it.ID }); j >= 0 {
			if fingerprintOf(df.Points[j]) == fingerprintOf(it.Point) {
				continue // written already
			}
			// Another point took the id in between: give the moved point a new one.
			it.ID = freshPointID(&next, used)
			it.Point.ID = it.ID
		} else {
			used[it.ID] = true
		}
		df.Points = append(df.Points, it.Point)
		changed = true
	}
	// Candidates have no id: match by content, counting copies.
	counts := func(list []TopicPoint) map[string]int {
		out := map[string]int{}
		for _, v := range list {
			out[pointContentFingerprint(v)]++
		}
		return out
	}
	planC, dstC := map[string]int{}, counts(df.Pending)
	for _, it := range p.Pending {
		planC[pointContentFingerprint(it.Point)]++
	}
	missing := map[string]int{}
	for fp, n := range planC {
		if n > dstC[fp] {
			missing[fp] = n - dstC[fp]
		}
	}
	for _, it := range p.Pending {
		fp := pointContentFingerprint(it.Point)
		if missing[fp] > 0 {
			df.Pending = append(df.Pending, it.Point)
			missing[fp]--
			changed = true
		}
	}
	if p.Kind == transferMerge {
		// Metadata additions, each only when not there already.
		for _, a := range p.AddedAliases {
			if a != "" && !slices.Contains(dst.Aliases, a) {
				dst.Aliases = append(dst.Aliases, a)
				changed = true
			}
		}
		if p.AddedPinned != "" {
			if p.AddedPinned[0] == '\n' {
				if !strings.HasSuffix(dst.Pinned, p.AddedPinned) {
					dst.Pinned += p.AddedPinned
					changed = true
				}
			} else if dst.Pinned == "" {
				dst.Pinned = p.AddedPinned
				changed = true
			}
		}
		for _, c := range p.AddedCategories {
			if !slices.Contains(dst.SensitiveCategories, c) {
				dst.SensitiveCategories = mergeSensitiveCategories(dst.SensitiveCategories, []string{c})
				changed = true
			}
		}
		if p.ParentAfter != p.ParentBefore && dst.Parent == p.ParentBefore {
			dst.Parent = p.ParentAfter
			changed = true
		}
	}
	if changed {
		img := topicImage{*dst, df}
		img.recount(now)
		dst = &img.Meta
		if err := s.writeImage(p.Target, dst, img.File, now); err != nil {
			return false, err
		}
		e.index(KindTopic, dst.Slug, dst.Name, dst.Tagging, dst.Note, dst.Updated)
		s.notify(KindTopic, dst.Slug, "metadata")
	}
	if p.Kind == transferMerge {
		ch, err := e.syncChildren(p)
		if err != nil {
			return changed, err
		}
		changed = changed || ch
	}
	return changed, nil
}

func sortedPending(items []transferPending) []transferPending {
	return sortedIndexed(items, func(v transferPending) int { return v.Index })
}

// moveChildren sets each recorded subtopic's parent to the destination when it still has the recorded parent and is
// the same topic (when the transfer left it there).
func (e *Engine) syncChildren(p *topicTransfer) (bool, error) {
	s := e.Store
	changed := false
	for _, c := range p.Children {
		t, ok := s.Topic(c.Slug)
		if !ok || !c.Created.IsZero() && !t.Created.UTC().Equal(c.Created) {
			continue
		}
		if t.Parent == c.After {
			continue
		}
		if t.Parent != c.Before {
			continue // changed since: leave it
		}
		if c.After != "" && closesCycle(t.Slug, c.After, TopicParents(s.Topics())) {
			continue
		}
		if err := s.editTopicParent(t.Slug, func(parent *string, tg *Tagging) { *parent = c.After }); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// takeFromSource removes from the source the points and candidates the plan moved (those still as they were), and for
// a merge removes the source topic once nothing is left. It returns what was taken this time. Callers hold topicMu.
func (e *Engine) takeFromSource(p *topicTransfer, now time.Time) (taken bool, err error) {
	s := e.Store
	if p.Kind != transferMerge {
		src, ok := s.Topic(p.Source)
		if !ok || !src.Created.UTC().Equal(p.SourceCreated) {
			return false, nil
		}
		sf, err := s.topicFile(p.Source)
		if err != nil {
			return false, err
		}
		byFrom := map[string]transferPoint{}
		for _, it := range p.Points {
			byFrom[it.From] = it
		}
		var kept []TopicPoint
		for _, pt := range sf.Points {
			it, ok := byFrom[pt.ID]
			if ok && fingerprintOf(pt) == fingerprintOf(it.Back) {
				taken = true
				continue
			}
			kept = append(kept, pt)
		}
		if !taken {
			return false, nil
		}
		sf.Points = kept
		img := topicImage{*src, sf}
		img.recount(now)
		if err := s.writeImage(p.Source, &img.Meta, img.File, now); err != nil {
			return false, err
		}
		e.index(KindTopic, src.Slug, src.Name, src.Tagging, src.Note, src.Updated)
		return true, nil
	}
	src, ok := s.Topic(p.Source)
	if !ok {
		return false, nil // removed already (or gone)
	}
	if !src.Created.UTC().Equal(p.SourceCreated) {
		return false, nil
	}
	sf, err := s.topicFile(p.Source)
	if err != nil {
		return false, err
	}
	left := sf
	byFrom := map[string]transferPoint{}
	for _, it := range p.Points {
		byFrom[it.From] = it
	}
	var keptPoints []TopicPoint
	for _, pt := range sf.Points {
		it, ok := byFrom[pt.ID]
		if ok && fingerprintOf(pt) == fingerprintOf(it.Back) {
			taken = true
			continue
		}
		keptPoints = append(keptPoints, pt)
	}
	left.Points = keptPoints
	planC := map[string]int{}
	for _, it := range p.Pending {
		planC[pointContentFingerprint(it.Point)]++
	}
	var keptPending []TopicPoint
	for _, pt := range sf.Pending {
		fp := pointContentFingerprint(pt)
		if planC[fp] > 0 {
			planC[fp]--
			taken = true
			continue
		}
		keptPending = append(keptPending, pt)
	}
	left.Pending = keptPending
	if len(left.Points) == 0 && len(left.Pending) == 0 {
		if !taken && len(sf.Points) == 0 && len(sf.Pending) == 0 {
			taken = true // an empty source is still taken away by the merge
		}
		if err := os.RemoveAll(s.path(KindTopic, p.Source)); err != nil {
			return taken, err
		}
		e.unindex(KindTopic, []string{p.Source})
		s.SearchIndexPurge()
		s.notify(KindTopic, p.Source, "metadata")
		return taken, nil
	}
	if !taken {
		return false, nil
	}
	if err := s.writeImage(p.Source, src, left, now); err != nil {
		return false, err
	}
	return true, nil
}

// finishTransfer writes what is still missing of a transfer and marks the batch applied (or undone when it is a
// reverse). It is safe to run again after a stop: only what is not written yet is written, matched by content, so
// ordinary changes made in between never leave the batch applying. Callers hold applyMu and topicMu.
func (e *Engine) finishTransfer(b *organizeBatch, now time.Time) error {
	p := b.Transfer
	if p == nil {
		return nil
	}
	// First take source items that match what was planned; any point or candidate of a merge that arrived after
	// the plan is planned now and moves along.
	if err := e.extendMergePlan(p); err != nil {
		return err
	}
	if _, err := e.writeTargetAdds(p, now); err != nil {
		if errors.Is(err, errTransferGone) {
			// The destination was removed or made again while this write waited: finish nothing more, leave the
			// source as it is, and settle the batch so neither topic stays blocked.
			e.logf("organizing batch %s: %s while it was being written; it turns stale and is left as it is", b.ID, err)
			b.State, b.Decided, b.Inflight, b.Transfer = kbwire.TopicBatchStale, now, nil, nil
			return nil
		}
		return err
	}
	if _, err := e.takeFromSource(p, now); err != nil {
		return err
	}
	// A merge moves subtopics that appeared after the plan too.
	if p.Kind == transferMerge {
		if err := e.addNewChildren(p); err != nil {
			return err
		}
	}
	b.State, b.Inflight = kbwire.TopicBatchApplied, nil
	if p.Reversing {
		b.State, b.Transfer = kbwire.TopicBatchUndone, nil
	}
	return nil
}

// extendMergePlan adds to the plan any point or candidate the source holds now that is not planned yet.
func (e *Engine) extendMergePlan(p *topicTransfer) error {
	if p.Kind != transferMerge {
		return nil
	}
	s := e.Store
	src, ok := s.Topic(p.Source)
	if !ok || !src.Created.UTC().Equal(p.SourceCreated) {
		return nil
	}
	sf, err := s.topicFile(p.Source)
	if err != nil {
		return err
	}
	from := map[string]bool{}
	for _, it := range p.Points {
		from[it.From] = true
	}
	if missing := len(sf.Points); missing > 0 {
		color := func(v TopicPoint) string { return fingerprintOf(v) }
		planned := map[string]int{}
		for _, it := range p.Points {
			planned[color(it.Back)]++
		}
		current := map[string]int{}
		for _, pt := range sf.Points {
			current[color(pt)]++
		}
		// Points already planned and still in the source are on their way; only content beyond that is new.
		extra := map[string]int{}
		for c, n := range current {
			if n > planned[c] {
				extra[c] = n - planned[c]
			}
		}
		if len(extra) > 0 {
			p.Points = append(p.Points, transferPoint{})
			p.Points = p.Points[:len(p.Points)-1]
			// The destination's ids make place for them when written (writeTargetAdds).
			for i, pt := range sf.Points {
				c := color(pt)
				if extra[c] > 0 && !from[pt.ID] {
					extra[c]--
					from[pt.ID] = true
					back := pt
					cp := clonePoint(pt)
					p.Points = append(p.Points, transferPoint{ID: cp.ID, From: back.ID, Index: i, Point: cp, Back: back})
				}
			}
		}
	}
	planC := map[string]int{}
	for _, it := range p.Pending {
		planC[pointContentFingerprint(it.Point)]++
	}
	currentC := map[string]int{}
	for _, pt := range sf.Pending {
		currentC[pointContentFingerprint(pt)]++
	}
	for i, pt := range sf.Pending {
		fp := pointContentFingerprint(pt)
		if planC[fp] > 0 {
			planC[fp]--
			continue
		}
		p.Pending = append(p.Pending, transferPending{Index: i, Point: pt})
	}
	return nil
}

// addNewChildren records subtopics of the source that the plan does not name yet.
func (e *Engine) addNewChildren(p *topicTransfer) error {
	s := e.Store
	seen := map[string]bool{}
	for _, c := range p.Children {
		seen[c.Slug] = true
	}
	for _, t := range s.Topics() {
		if t.Parent == p.Source && t.Slug != p.Target && !seen[t.Slug] {
			p.Children = append(p.Children, transferChild{Slug: t.Slug, Created: t.Created.UTC(), Before: p.Source, After: p.Target})
		}
	}
	return nil
}

// commitTransfer records the transfer plan as applying before touching any topic, writes it, and marks it applied.
func (e *Engine) commitTransfer(l *organizeLog, b *organizeBatch, p *topicTransfer, now time.Time) error {
	b.Transfer = p
	b.Inflight = &organizeInflight{Resume: b.State}
	b.State, b.Decided = kbwire.TopicBatchApplying, now
	id := b.ID
	if err := e.Store.writeOrganize(*l, now); err != nil {
		return err
	}
	b = l.find(id)
	if err := e.finishTransfer(b, now); err != nil {
		// Left applying on disk: the next call finishes what is missing (finishTransfer is idempotent).
		return errors.Join(err, e.Store.writeOrganize(*l, now))
	}
	return e.Store.writeOrganize(*l, now)
}

// undoMergeMeta takes back the merge's metadata additions and moved subtopics from the destination - only the values
// the merge added and only when they are still there (or the field is untouched); later edits stay. Callers hold topicMu.
func (e *Engine) undoMergeMeta(p *topicTransfer, dst *Topic, df *topicFile, now time.Time, ops *[]TopicOpResult) (bool, error) {
	s := e.Store
	changed := false
	for _, a := range p.AddedAliases {
		if j := slices.Index(dst.Aliases, a); j >= 0 {
			dst.Aliases = slices.Delete(dst.Aliases, j, j+1)
			changed = true
		}
	}
	if p.AddedPinned != "" && strings.HasSuffix(dst.Pinned, p.AddedPinned) {
		if p.AddedPinned[0] == '\n' {
			dst.Pinned = dst.Pinned[:len(dst.Pinned)-len(p.AddedPinned)]
		} else if dst.Pinned == p.AddedPinned {
			dst.Pinned = ""
		}
		changed = true
	}
	if len(p.AddedCategories) > 0 {
		kept := slices.DeleteFunc(slices.Clone(dst.SensitiveCategories), func(c string) bool { return slices.Contains(p.AddedCategories, c) })
		if len(kept) != len(dst.SensitiveCategories) {
			dst.SensitiveCategories = kept
			changed = true
		}
	}
	if p.ParentAfter != p.ParentBefore && dst.Parent == p.ParentAfter {
		dst.Parent = p.ParentBefore
		changed = true
	}
	for i := len(p.Children) - 1; i >= 0; i-- {
		c := p.Children[i]
		t, ok := s.Topic(c.Slug)
		if !ok || !c.Created.IsZero() && !t.Created.UTC().Equal(c.Created) {
			*ops = append(*ops, transferSkipped(c.Slug, "child gone or made again"))
			continue
		}
		if t.Parent != c.After {
			*ops = append(*ops, transferSkipped(c.Slug, "child changed"))
			continue
		}
		if c.Before != "" && (c.Before == t.Slug || closesCycle(t.Slug, c.Before, TopicParents(s.Topics()))) {
			*ops = append(*ops, transferSkipped(c.Slug, "child parent would close a cycle"))
			continue
		}
		if err := s.editTopicParent(c.Slug, func(parent *string, tg *Tagging) { *parent = c.Before }); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// undoParts undoes a transfer against the topics as they are now: unchanged moved items go back to the source, while
// items changed since, or new items, stay at the destination and are named. It reports how many moved items went back
// (plus one when a merged source topic was recreated). Callers hold applyMu and topicMu.
func (e *Engine) undoParts(p *topicTransfer, now time.Time) (restored int, ops []TopicOpResult, err error) {
	s := e.Store
	src, srcOk := s.Topic(p.Source)
	srcPresent := srcOk && src.Created.UTC().Equal(p.SourceCreated)
	switch {
	case p.Kind == transferMerge:
		if pathExists(s.path(KindTopic, p.Source)) {
			ops = append(ops, transferSkipped(p.Source, "topic exists again; source cannot be restored"))
			for _, it := range p.Points {
				ops = append(ops, transferSkipped(p.Target, "point stays: source cannot be restored: "+it.ID))
			}
			return 0, ops, nil
		}
	case srcPresent:
	default:
		ops = append(ops, transferSkipped(p.Source, "topic gone or made again"))
		for _, it := range p.Points {
			ops = append(ops, transferSkipped(p.Target, "point stays: source cannot be restored: "+it.ID))
		}
		return 0, ops, nil
	}
	dst, ok := s.Topic(p.Target)
	if !ok || !dst.Created.UTC().Equal(p.TargetCreated) {
		ops = append(ops, transferSkipped(p.Target, "topic gone or made again"))
		return 0, ops, nil
	}
	df, err := s.topicFile(p.Target)
	if err != nil {
		return 0, nil, err
	}
	var back []transferPoint
	var backPending []transferPending
	for _, it := range p.Points {
		j := slices.IndexFunc(df.Points, func(v TopicPoint) bool { return v.ID == it.ID })
		switch {
		case j < 0:
			ops = append(ops, transferSkipped(p.Target, "point changed or gone: "+it.ID))
		case fingerprintOf(df.Points[j]) != fingerprintOf(it.Point):
			ops = append(ops, transferSkipped(p.Target, "point changed: "+it.ID))
		default:
			df.Points = slices.Delete(df.Points, j, j+1)
			back = append(back, it)
		}
	}
	for _, it := range p.Pending {
		fp := pointContentFingerprint(it.Point)
		j := slices.IndexFunc(df.Pending, func(v TopicPoint) bool { return pointContentFingerprint(v) == fp })
		if j < 0 {
			ops = append(ops, transferSkipped(p.Target, "candidate changed or gone"))
			continue
		}
		df.Pending = slices.Delete(df.Pending, j, j+1)
		backPending = append(backPending, it)
	}
	if len(back)+len(backPending) == 0 && (p.Kind != transferMerge || len(p.Points)+len(p.Pending) > 0) {
		// Nothing can go back: leave both topics as they are and keep the batch applied, to try again later.
		ops = append(ops, transferSkipped(p.Target, "nothing could be put back"))
		return 0, ops, nil
	}
	// The destination loses what goes back, and a merge loses its metadata additions and subtopics.
	metaChanged := false
	if p.Kind == transferMerge {
		metaChanged, err = e.undoMergeMeta(p, dst, &df, now, &ops)
		if err != nil {
			return 0, ops, err
		}
	}
	if len(back)+len(backPending) > 0 || metaChanged {
		img := topicImage{*dst, df}
		img.recount(now)
		if err := s.writeImage(p.Target, &img.Meta, img.File, now); err != nil {
			return 0, ops, err
		}
		e.index(KindTopic, dst.Slug, dst.Name, dst.Tagging, dst.Note, dst.Updated)
		s.notify(KindTopic, dst.Slug, "metadata")
	}
	srcFile := topicFile{Next: 1}
	if srcPresent {
		srcFile, err = s.topicFile(p.Source)
		if err != nil {
			return 0, ops, err
		}
	}
	for _, it := range sortedIndexed(back, func(v transferPoint) int { return v.Index }) {
		srcFile.Points = insertAt(srcFile.Points, it.Back, it.Index)
		var num int
		if _, e2 := fmt.Sscanf(it.Back.ID, "p%d", &num); e2 == nil {
			srcFile.Next = max(srcFile.Next, num+1)
		}
	}
	for _, it := range sortedIndexed(backPending, func(v transferPending) int { return v.Index }) {
		idx := min(it.Index, len(srcFile.Pending))
		srcFile.Pending = append(srcFile.Pending, TopicPoint{})
		copy(srcFile.Pending[idx+1:], srcFile.Pending[idx:])
		srcFile.Pending[idx] = it.Point
	}
	var meta Topic
	switch {
	case p.Kind == transferMerge:
		if p.SourceMeta != nil {
			meta = *p.SourceMeta
		}
		meta.Slug = p.Source
		meta.Created = p.SourceCreated
		if meta.Created.IsZero() {
			meta.Created = now
		}
	case srcPresent:
		meta = *src
	default:
		for _, it := range back {
			ops = append(ops, transferSkipped(p.Target, "point stays: source cannot be restored: "+it.ID))
		}
		return 0, ops, nil
	}
	img := topicImage{Meta: meta, File: srcFile}
	img.recount(now)
	if err := s.writeImage(p.Source, &img.Meta, img.File, now); err != nil {
		return 0, ops, err
	}
	e.index(KindTopic, img.Meta.Slug, img.Meta.Name, img.Meta.Tagging, img.Meta.Note, img.Meta.Updated)
	s.notify(KindTopic, p.Source, "metadata")
	return len(back) + len(backPending) + 1, ops, nil
}

// undoTransfer is the user's undo of an applied transfer: unchanged items go back, changed or new ones stay and are
// named. Good parts undo and are reported; when nothing at all can be put back the batch stays applied, to try again.
func (e *Engine) undoTransfer(l *organizeLog, b *organizeBatch, now time.Time) (TopicOrganizeResult, error) {
	p := b.Transfer
	res := TopicOrganizeResult{Batch: b.ID}
	if p == nil {
		return res, ErrConflict
	}
	restored, ops, err := e.undoParts(p, now)
	if err != nil {
		return res, err
	}
	res.Ops = append(res.Ops, ops...)
	if restored == 0 {
		res.Ops = append(res.Ops, TopicOpResult{Topic: b.Edits[0].Topic, Op: transferKind, Outcome: kbwire.TopicOpSkipped, Reason: kbwire.TopicOpChanged, Detail: "nothing could be put back; the batch stays applied"})
		return res, e.Store.writeOrganize(*l, now)
	}
	b.State, b.Decided, b.Transfer = kbwire.TopicBatchUndone, now, nil
	res.Ops = append(res.Ops, TopicOpResult{Topic: b.Edits[0].Topic, Op: transferKind, Outcome: kbwire.TopicOpUndone})
	return res, e.Store.writeOrganize(*l, now)
}

func transferSkipped(slug, why string) TopicOpResult {
	return TopicOpResult{Topic: slug, Op: transferKind, Outcome: kbwire.TopicOpSkipped, Reason: kbwire.TopicOpChanged, Detail: why}
}

const transferKind = kbwire.TopicOpMergeInto

// confirmMerge applies a pending merge proposal as the user confirmed it. New points or candidates in either topic
// while it waited move along; what must still hold is that both are the same topics with the same parent and holder,
// and that together they stay within maxTopicPoints.
func (e *Engine) confirmMerge(l *organizeLog, b *organizeBatch, now time.Time) (TopicOrganizeResult, error) {
	m := b.merge()
	s := e.Store
	r := TopicOrganizeResult{Batch: b.ID, Ops: []TopicOpResult{{Topic: m.Topic, Op: transferKind, Outcome: TopicOpApplied}}}
	if err := l.waits(m.Topic, m.MergeInto); err != nil {
		return r, err
	}
	src, a := s.transferImage(m.Topic)
	dst, z := s.transferImage(m.MergeInto)
	if a != nil && !errors.Is(a, ErrNotFound) {
		return r, a
	}
	if z != nil && !errors.Is(z, ErrNotFound) {
		return r, z
	}
	stale := func() (TopicOrganizeResult, error) {
		b.State, b.Decided = kbwire.TopicBatchStale, now
		r.Stale = true
		r.Ops[0].Outcome, r.Ops[0].Reason = TopicOpDropped, kbwire.TopicOpStale
		return r, s.writeOrganize(*l, now)
	}
	if a != nil || z != nil || len(b.Edits) != 1 || m.Topic == m.MergeInto ||
		treeFingerprint(&src.Meta) != b.SourceTree || treeFingerprint(&dst.Meta) != b.TargetTree ||
		len(src.File.Points)+len(dst.File.Points) > maxTopicPoints {
		return stale()
	}
	all := s.Topics()
	p := buildMergePlan(src, dst, all, now)
	b.Applier = UserWriter
	return r, e.commitTransfer(l, b, p, now)
}
