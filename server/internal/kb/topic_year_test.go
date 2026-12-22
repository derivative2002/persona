package kb

import (
	"testing"
	"time"
)

func TestRepairPointYears(t *testing.T) {
	e := testEngine(t, nil)
	s := e.Store
	// "sample" has no archive from before 2026: the 2024/2025 dates are read as written early.
	for _, d := range []string{"2026-02-01", "2026-02-02", "2026-04-01"} {
		if err := writeFile(s.path(KindChat, "sample", "messages", d+".md"), nil); err != nil {
			t.Fatal(err)
		}
	}
	// "older" was archived in 2025 already: its 2025 point may be a genuine old point whose day was pruned.
	for _, d := range []string{"2025-12-29", "2026-11-30"} {
		if err := writeFile(s.path(KindChat, "older", "messages", d+".md"), nil); err != nil {
			t.Fatal(err)
		}
	}
	var f topicFile
	for _, d := range []string{"2024-02-01", "2025-02-02", "2025-04-01", "2024-02-29", "2025-02-01"} {
		f.Points = append(f.Points, TopicPoint{ID: d, When: d, Sources: []TopicSource{{Kind: KindChat, ID: "sample", Day: d}}})
	}
	f.Points = append(f.Points, TopicPoint{ID: "old", When: "2025-11-30", Sources: []TopicSource{{Kind: KindChat, ID: "older", Day: "2025-11-30"}}})
	putTopic(t, e, &Topic{Slug: "beds", Name: "Beds"}, f)
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	for i, n := range []int{3, 3, 0} {
		changes, err := e.RepairPointYears(now, i == 0)
		if err != nil || len(changes) != n {
			t.Fatalf("%v %v", changes, err)
		}
		want := map[string]string{"2024-02-01": "2024-02-01", "2025-02-02": "2025-02-02", "2025-04-01": "2025-04-01",
			"2024-02-29": "2024-02-29", "2025-02-01": "2025-02-01", "old": "2025-11-30"}
		if i > 0 {
			want["2024-02-01"], want["2025-02-01"], want["2025-02-02"] = "2026-02-01", "2026-02-01", "2026-02-02"
		}
		for _, p := range s.TopicPoints("beds") {
			if p.When != want[p.ID] || p.Sources[0].Day != want[p.ID] {
				t.Fatal(p)
			}
		}
	}
	var history []PointYearChange
	if _, err := readJSON(s.path(KindTopic, "beds", ".year-repair.json"), &history); err != nil || len(history) != 3 {
		t.Fatal(history, err)
	}
}
