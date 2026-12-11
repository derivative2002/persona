package recordingwire

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/kbwire"
)

func TestTranscriptOfRecordDeduplicatesLaggedZeroLengthCaptions(t *testing.T) {
	hub := []kbwire.RecordingSegment{
		{Start: 1.76, End: 3.00, Text: "Hello everyone, let us begin."},
		{Start: 4.06, End: 6.94, Text: "Please walk through the launch schedule today."},
		{Start: 17.90, End: 20.26, Text: "Can you check next Monday's calendar for me?"},
		{Start: 173.42, End: 175.54, Text: "Okay, let us check the shared document next."},
	}
	device := []kbwire.RecordingSegment{
		// Lagged by ~37-42 s, zero-length (start == end), combining / paraphrasing the first hub lines.
		{Start: 44.0, End: 44.0, Text: "Hello everyone, let us begin. Please walk through the launch schedule today."},
		// Lagged zero-length duplicate of the calendar question (~39 s later).
		{Start: 59.0, End: 59.0, Text: "Can you check next Monday's calendar for me?"},
		// Genuinely un-transcribed utterance during a hub gap: must be preserved.
		{Start: 161.0, End: 161.0, Text: "Wait, can you summarize the slide on screen right now?"},
		// Lagged zero-length duplicate of the 173.42 s hub line (~30 s later).
		{Start: 203.0, End: 203.0, Text: "Okay, let us check the shared document next."},
		// Repeat of an earlier sentence well past the 60 s lag window: must be preserved.
		{Start: 120.0, End: 120.0, Text: "Hello everyone, let us begin."},
	}

	got := TranscriptOfRecord(true, device, hub)
	var texts []string
	var sources []string
	for _, sg := range got {
		texts = append(texts, sg.Text)
		sources = append(sources, sg.Source)
	}
	wantTexts := []string{
		"Hello everyone, let us begin.",
		"Please walk through the launch schedule today.",
		"Can you check next Monday's calendar for me?",
		"Hello everyone, let us begin.",
		"Wait, can you summarize the slide on screen right now?",
		"Okay, let us check the shared document next.",
	}
	wantSources := []string{
		SourceHub,
		SourceHub,
		SourceHub,
		SourceDevice,
		SourceDevice,
		SourceHub,
	}
	if !slices.Equal(texts, wantTexts) {
		t.Fatalf("texts = %#v\nwant  = %#v", texts, wantTexts)
	}
	if !slices.Equal(sources, wantSources) {
		t.Fatalf("sources = %#v\nwant    = %#v", sources, wantSources)
	}
}

func TestTranscriptOfRecordDeduplicatesCJKAndShortZeroLengthCaptions(t *testing.T) {
	hub := []kbwire.RecordingSegment{
		{Start: 2.0, End: 6.5, Text: "今天我们先过一下发布清单，确认下周的安排。"},
		{Start: 10.0, End: 11.0, Text: "好的"},
	}
	device := []kbwire.RecordingSegment{
		// CJK caption lagged by 38 s with slight punctuation difference.
		{Start: 44.0, End: 44.0, Text: "今天我们先过一下发布清单确认下周的安排"},
		// Exact short zero-length duplicate within 45 s.
		{Start: 40.0, End: 40.0, Text: "好的。"},
		// Different short utterance during a gap must stay.
		{Start: 50.0, End: 50.0, Text: "收到"},
		// Short timed segment (not zero-length) in an uncovered gap must stay.
		{Start: 25.0, End: 26.0, Text: "好的"},
	}

	got := TranscriptOfRecord(true, device, hub)
	var devTexts []string
	for _, sg := range got {
		if sg.Source == SourceDevice {
			devTexts = append(devTexts, sg.Text)
		}
	}
	wantDev := []string{"好的", "收到"}
	if !slices.Equal(devTexts, wantDev) {
		t.Fatalf("preserved device segments = %#v, want %#v", devTexts, wantDev)
	}
}

func TestTranscriptOfRecordDeviceModeUnchanged(t *testing.T) {
	device := []kbwire.RecordingSegment{
		{Start: 44.0, End: 44.0, Text: "Hello everyone, let us begin."},
	}
	hub := []kbwire.RecordingSegment{
		{Start: 2.0, End: 3.0, Text: "Hello everyone, let us begin."},
	}
	got := TranscriptOfRecord(false, device, hub)
	if len(got) != 1 || got[0].Text != device[0].Text {
		t.Fatalf("device mode returned %+v, want unchanged device slice", got)
	}
}
