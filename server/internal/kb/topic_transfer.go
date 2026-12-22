package kb

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// Transfers span files, so the private log keeps both images until undo expires.
// The destination is installed before anything leaves the source.
type topicImage struct {
	Meta Topic
	File topicFile
}
type topicTransfer struct {
	Before, After []topicImage
	IDs           map[string]string
	Reversing     bool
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

func newTransfer(dst, src topicImage) *topicTransfer {
	before := []topicImage{dst, src}
	return &topicTransfer{Before: before, After: slices.Clone(before), IDs: map[string]string{}}
}

func (p *topicTransfer) appendPoints(points []TopicPoint) {
	f := &p.After[0].File
	used := map[string]bool{}
	f.Next = max(f.Next, 1)
	for _, pt := range f.Points {
		used[pt.ID] = true
	}
	for _, pt := range points {
		old := pt.ID
		for used[pt.ID] || pt.ID == "" {
			pt.ID = fmt.Sprintf("p%d", f.Next)
			f.Next++
		}
		var n int
		if _, err := fmt.Sscanf(pt.ID, "p%d", &n); err == nil {
			f.Next = max(f.Next, n+1)
		}
		used[pt.ID] = true
		p.IDs[old] = pt.ID
		f.Points = append(f.Points, pt)
	}
}

// A restart can find points written but metadata not written yet. Accept only
// those two known versions of each file, never overwrite an unrelated edit.
func (e *Engine) finishTransfer(b *organizeBatch) error {
	p := b.Transfer
	s := e.Store
	if len(p.Before) < 2 || len(p.Before) != len(p.After) {
		return ErrConflict
	}
	for i, old := range p.Before {
		next := p.After[i]
		slug := old.Meta.Slug
		if slug == "" {
			slug = next.Meta.Slug
		}
		if slug == "" || SafeID(slug) != slug || (next.Meta.Slug != "" && next.Meta.Slug != slug) {
			return ErrConflict
		}
		var meta Topic
		if _, err := readJSON(s.entityPath(KindTopic, slug), &meta); err != nil {
			return err
		}
		f, err := s.topicFile(slug)
		if err != nil {
			return err
		}
		matches := func(v, a, z any) bool { h := fingerprintOf(v); return h == fingerprintOf(a) || h == fingerprintOf(z) }
		if !matches(meta, old.Meta, next.Meta) || !matches(f, old.File, next.File) {
			return ErrConflict
		}
	}
	for i, img := range p.After {
		t := &img.Meta
		if t.Slug == "" {
			slug := p.Before[i].Meta.Slug
			if err := os.RemoveAll(s.path(KindTopic, slug)); err != nil {
				return err
			}
			e.unindex(KindTopic, []string{slug})
			s.SearchIndexPurge()
			s.notify(KindTopic, slug, "metadata")
			continue
		}
		if fingerprintOf(img.File) != fingerprintOf(p.Before[i].File) || p.Before[i].Meta.Slug == "" {
			if err := writeJSON(s.path(KindTopic, t.Slug, topicPointsFile), img.File); err != nil {
				return err
			}
			if err := s.writeTopicSummary(t, img.File.Points); err != nil {
				return err
			}
		}
		s.metaMu.Lock()
		err := writeJSON(s.entityPath(KindTopic, t.Slug), t)
		s.metaMu.Unlock()
		if err != nil {
			return err
		}
		s.notify(KindTopic, t.Slug, "metadata")
		e.index(KindTopic, t.Slug, t.Name, t.Tagging, t.Note, t.Updated)
	}
	b.State, b.Inflight = kbwire.TopicBatchApplied, nil
	if p.Reversing {
		b.State, b.Transfer = kbwire.TopicBatchUndone, nil
	}
	return nil
}

func (e *Engine) commitTransfer(l *organizeLog, b *organizeBatch, p *topicTransfer, now time.Time) error {
	original := *b
	b.Transfer = p
	b.Inflight = &organizeInflight{Resume: b.State}
	b.State, b.Decided = kbwire.TopicBatchApplying, now
	id := b.ID
	if err := e.Store.writeOrganize(*l, now); err != nil {
		return err
	}
	b = l.find(id)
	if err := e.finishTransfer(b); err != nil {
		// On a synchronous failure restore both sides. If that too fails the
		// durable applying plan remains replayable.
		p.Before, p.After = p.After, p.Before

		if back := e.finishTransfer(b); back != nil {
			return errors.Join(err, back)
		}
		*b = original
		if original.State == "" {
			l.Batches = slices.DeleteFunc(l.Batches, func(v organizeBatch) bool { return v.ID == id })
		}
		return errors.Join(err, e.Store.writeOrganize(*l, now))
	}
	return e.Store.writeOrganize(*l, now)
}

// Undo restores the pair together. A changed point is not copied back from
// history: it might have been explicitly forgotten in the meantime.
func (e *Engine) undoTransfer(l *organizeLog, b *organizeBatch, now time.Time) (TopicOrganizeResult, error) {
	p := b.Transfer
	if len(p.Before) < 2 || len(p.After) != len(p.Before) {
		return TopicOrganizeResult{}, ErrConflict
	}
	res := TopicOrganizeResult{Batch: b.ID}
	back := &topicTransfer{Reversing: true}
	images := slices.Clone(p.Before)
	for i, was := range images {
		after := p.After[i]
		cur, err := e.Store.transferImage(was.Meta.Slug)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return res, err
		}
		restore := was
		if after.Meta.Slug == "" {
			if pathExists(e.Store.path(KindTopic, was.Meta.Slug)) {
				cur = was
			}
		} else if err == nil && cur.Meta.Created.Equal(after.Meta.Created) {
			// Preserve independent edits, including tags and notes.
			restore.Meta = cur.Meta
			if cur.Meta.Parent == after.Meta.Parent {
				restore.Meta.Parent = was.Meta.Parent
			}
			if slices.Equal(cur.Meta.Aliases, after.Meta.Aliases) {
				restore.Meta.Aliases = was.Meta.Aliases
			} else if !slices.Equal(was.Meta.Aliases, after.Meta.Aliases) {
				res.Ops = append(res.Ops, transferSkipped(cur.Meta.Slug, "aliases changed"))
			}
			if cur.Meta.Pinned == after.Meta.Pinned {
				restore.Meta.Pinned = was.Meta.Pinned
			} else if was.Meta.Pinned != after.Meta.Pinned {
				res.Ops = append(res.Ops, transferSkipped(cur.Meta.Slug, "confirmed facts changed"))
			}
			restore.Meta.Points, restore.Meta.Chats, restore.Meta.Projects = was.Meta.Points, was.Meta.Chats, was.Meta.Projects
			restore.Meta.Waiting, restore.Meta.WaitingSince, restore.Meta.Dirty = was.Meta.Waiting, was.Meta.WaitingSince, was.Meta.Dirty
			restore.Meta.Updated = now
		}
		changed := !cur.Meta.Created.Equal(after.Meta.Created) || cur.Meta.Slug != after.Meta.Slug || fingerprintOf(cur.File) != fingerprintOf(after.File)
		if i >= 2 && (changed || treeFingerprint(&cur.Meta) != treeFingerprint(&after.Meta)) {
			res.Ops = append(res.Ops, transferSkipped(was.Meta.Slug, "child changed"))
			continue
		}
		if i == 0 && changed && cur.Meta.Created.Equal(after.Meta.Created) && cur.Meta.Slug == after.Meta.Slug && fingerprintOf(cur.File.Pending) == fingerprintOf(after.File.Pending) {
			// Keep unrelated additions and edits. Only unchanged imports go back.
			source := &images[1]
			restore.File = cur.File
			restore.File.Points = slices.Clone(cur.File.Points)
			var returned []TopicPoint
			for _, pt := range source.File.Points {
				id := p.IDs[pt.ID]
				expected := pt
				expected.ID = id
				j := slices.IndexFunc(restore.File.Points, func(v TopicPoint) bool { return v.ID == id && fingerprintOf(v) == fingerprintOf(expected) })
				if j < 0 {
					res.Ops = append(res.Ops, transferSkipped(cur.Meta.Slug, "point changed: "+id))
					continue
				}
				returned = append(returned, pt)
				restore.File.Points = slices.Delete(restore.File.Points, j, j+1)
			}
			source.File.Points = returned
			source.recount(now)
			restore.File.Pending = was.File.Pending
			restore.recount(now)
			changed = false
		}
		if changed {
			res.Ops = append(res.Ops, transferSkipped(was.Meta.Slug, "transfer pair changed or slug reused"))
			b.State, b.Decided = kbwire.TopicBatchUndone, now
			return res, e.Store.writeOrganize(*l, now)
		}
		back.Before = append(back.Before, cur)
		back.After = append(back.After, restore)
	}
	// Restore the source before taking its points out of the destination.
	back.Before[0], back.Before[1] = back.Before[1], back.Before[0]
	back.After[0], back.After[1] = back.After[1], back.After[0]
	res.Ops = append(res.Ops, TopicOpResult{Topic: b.Edits[0].Topic, Op: transferKind, Outcome: TopicOpUndone})
	return res, e.commitTransfer(l, b, back, now)
}

func transferSkipped(slug, why string) TopicOpResult {
	return TopicOpResult{Topic: slug, Op: transferKind, Outcome: kbwire.TopicOpSkipped, Reason: kbwire.TopicOpChanged, Detail: why}
}

const transferKind = TopicOpMergeInto

func (e *Engine) confirmMerge(l *organizeLog, b *organizeBatch, now time.Time) (TopicOrganizeResult, error) {
	m := b.merge()
	s := e.Store
	r := TopicOrganizeResult{Batch: b.ID, Ops: []TopicOpResult{{Topic: m.Topic, Op: transferKind, Outcome: TopicOpApplied}}}
	if err := l.waits(m.Topic, m.MergeInto); err != nil {
		return r, err
	}
	src, a := s.transferImage(m.Topic)
	dst, z := s.transferImage(m.MergeInto)
	for _, err := range []error{a, z} {
		if err != nil && !errors.Is(err, ErrNotFound) {
			return r, err
		}
	}
	if a != nil || z != nil || len(b.Edits) != 1 || m.Topic == m.MergeInto || src.fingerprint() != b.SourceFP || dst.fingerprint() != b.TargetFP || len(src.File.Points)+len(dst.File.Points) > maxTopicPoints {
		b.State, b.Decided = kbwire.TopicBatchStale, now
		r.Stale = true
		r.Ops[0].Outcome, r.Ops[0].Reason = TopicOpDropped, kbwire.TopicOpStale
		return r, s.writeOrganize(*l, now)
	}
	p := newTransfer(dst, src)
	p.appendPoints(src.File.Points)
	out := &p.After[0]
	out.File.Pending = append(out.File.Pending, src.File.Pending...)
	if w := src.Meta.WaitingSince; !w.IsZero() && (out.Meta.WaitingSince.IsZero() || w.Before(out.Meta.WaitingSince)) {
		out.Meta.WaitingSince = w
	}
	out.recount(now)
	union := func(a, b []string, limit int) []string {
		a = slices.Clone(a)
		for _, v := range b {
			if len(a) < limit && v != "" && !slices.Contains(a, v) {
				a = append(a, v)
			}
		}
		return a
	}
	out.Meta.Aliases = union(dst.Meta.Aliases, append([]string{src.Meta.Name}, src.Meta.Aliases...), len(dst.Meta.Aliases)+len(src.Meta.Aliases)+1)
	out.Meta.Chats = union(union(out.Meta.Chats, dst.Meta.Chats, maxTopicLinks), src.Meta.Chats, maxTopicLinks)
	out.Meta.Projects = union(union(out.Meta.Projects, dst.Meta.Projects, maxTopicLinks), src.Meta.Projects, maxTopicLinks)
	out.Meta.SensitiveCategories = mergeSensitiveCategories(dst.Meta.SensitiveCategories, src.Meta.SensitiveCategories)
	if src.Meta.Pinned != "" {
		if out.Meta.Pinned != "" {
			out.Meta.Pinned += "\n"
		}
		out.Meta.Pinned += src.Meta.Pinned
	}
	all := s.Topics()
	parents := TopicParents(all)
	if closesCycle(m.Topic, m.MergeInto, parents) {
		out.Meta.Parent = src.Meta.Parent
	}
	p.After[1] = topicImage{}
	for _, child := range all {
		if child.Parent != m.Topic || child.Slug == m.MergeInto {
			continue
		}
		if err := l.waits(child.Slug); err != nil {
			return r, err
		}
		img, err := s.transferImage(child.Slug)
		if err != nil {
			return r, err
		}
		p.Before = append(p.Before, img)
		img.Meta.Parent = m.MergeInto
		p.After = append(p.After, img)
	}
	b.Applier = UserWriter
	return r, e.commitTransfer(l, b, p, now)
}
