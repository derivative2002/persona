package kb

import (
	"testing"
	"time"
)

func TestRepairPointYears(t *testing.T) {
	e := testEngine(t, nil)
	s := e.Store
	for _, d := range []string{"2026-02-01", "2025-02-02", "2026-02-02", "2026-04-01", "2025-03-01"} {
		if err := writeFile(s.path(KindChat, "sample", "messages", d+".md"), nil); err != nil {
			t.Fatal(err)
		}
	}
	var f topicFile
	for _, d := range []string{"2024-02-01", "2025-02-02", "2025-04-01", "2024-02-29", "2025-02-01"} {
		f.Points = append(f.Points, TopicPoint{ID: d, When: d, Sources: []TopicSource{{Kind: KindChat, ID: "sample", Day: d}}})
	}
	putTopic(t, e, &Topic{Slug: "beds", Name: "Beds"}, f)
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	for i, n := range []int{2, 2, 0} {
		changes, err := e.RepairPointYears(now, i == 0)
		if err != nil || len(changes) != n {
			t.Fatalf("%v %v", changes, err)
		}
		for j, p := range s.TopicPoints("beds") {
			want := p.ID
			if i > 0 && (j == 0 || j == 4) {
				want = "2026-02-01"
			}
			if p.When != want || p.Sources[0].Day != want {
				t.Fatal(p)
			}
		}
	}
	var history []PointYearChange
	if _, err := readJSON(s.path(KindTopic, "beds", ".year-repair.json"), &history); err != nil || len(history) != 2 {
		t.Fatal(history, err)
	}
}
