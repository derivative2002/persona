package kb

import (
	"os"
	"strings"
	"time"
)

// PointYearChange identifies both dates to put back without retaining a copy of the knowledge.
type PointYearChange struct {
	Topic, Point, Before, After string
	Source                      int
}

// RepairPointYears checks archive filenames only. A point confirmed again on another
// day is not backdated to match an older source. Preview never writes a journal.
func (e *Engine) RepairPointYears(now time.Time, preview bool) ([]PointYearChange, error) {
	s := e.Store
	if !preview && s.ReadOnly() {
		return nil, ErrReadOnly
	}
	today := now.In(s.Zone()).Format(time.DateOnly)
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	s.topicMu.Lock()
	defer s.topicMu.Unlock()
	var changes []PointYearChange
	for _, t := range s.Topics() {
		f, err := s.topicFile(t.Slug)
		if err != nil {
			return changes, err
		}
		start := len(changes)
		for i := range f.Points {
			p := &f.Points[i]
			before := p.When
			for j, src := range p.Sources {
				if src.Kind != KindChat || src.Day != before || src.ID == "" || SafeID(src.ID) != src.ID {
					continue
				}
				after := s.correctedPointDay(src, today)
				if after == "" || (p.When != before && after != p.When) {
					continue
				}
				changes = append(changes, PointYearChange{t.Slug, p.ID, before, after, j})
				p.Sources[j].Day, p.When = after, after
			}
		}
		if preview || start == len(changes) {
			continue
		}
		// Write ahead, under the topic so forgetting it removes the journal too.
		path := s.path(KindTopic, t.Slug, ".year-repair.json")
		var history []PointYearChange
		if _, err := readJSON(path, &history); err != nil {
			return changes, err
		}
		if err := writeJSON(path, append(history, changes[start:]...)); err != nil {
			return changes, err
		}
		if err := s.writeTopic(t, f, now.UTC()); err != nil {
			return changes, err
		}
		e.index(KindTopic, t.Slug, t.Name, t.Tagging, t.Note, t.Updated)
	}
	return changes, nil
}

func (s *Store) correctedPointDay(src TopicSource, today string) string {
	day, err := time.Parse(time.DateOnly, src.Day)
	if err != nil || day.Year() >= 9998 || src.Day[:4] >= today[:4] {
		return ""
	}
	file := func(d string) string { return s.path(KindChat, src.ID, "messages", d+".md") }
	if _, err := os.Stat(file(src.Day)); !os.IsNotExist(err) {
		return ""
	}
	for years := 1; years <= 2; years++ {
		d := day.AddDate(years, 0, 0).Format(time.DateOnly)
		if d > today || d[5:] != src.Day[5:] {
			break
		}
		info, err := os.Stat(file(d))
		if err == nil && info.Mode().IsRegular() {
			if !s.chatArchivePrecedes(src.ID, d) {
				return ""
			}
			return d
		}
		if !os.IsNotExist(err) {
			break
		}
	}
	return ""
}

// chatArchivePrecedes reports positive evidence that the chat has no archive from before the corrected day's year:
// any day file dated in an earlier year means the chat was already archived then, so the claimed older date may be a
// genuine old point whose own day file was pruned past the text retention. Without such a trace the missing day is
// taken as the year having been written early.
func (s *Store) chatArchivePrecedes(id, day string) bool {
	entries, err := os.ReadDir(s.path(KindChat, id, "messages"))
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".md") {
			continue
		}
		if d, ok := strings.CutSuffix(name, ".md"); ok && len(d) == len(time.DateOnly) && d[:4] < day[:4] {
			return false
		}
	}
	return true
}
