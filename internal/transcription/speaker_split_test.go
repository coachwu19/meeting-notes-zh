package transcription

import (
	"testing"

	"scriberr/internal/models"
	"scriberr/internal/transcription/interfaces"
)

func overlapBest(start, end float64, diar []interfaces.DiarizationSegment) string {
	u := &UnifiedTranscriptionService{}
	return u.findBestSpeakerForSegment(start, end, diar)
}

func w(start, end float64, text string) interfaces.TranscriptWord {
	return interfaces.TranscriptWord{Start: start, End: end, Word: text}
}

func TestSplitSegmentsBySpeakerCutsAtTurns(t *testing.T) {
	diar := []interfaces.DiarizationSegment{
		{Start: 0, End: 2.0, Speaker: "SPEAKER_00"},
		{Start: 2.0, End: 4.0, Speaker: "SPEAKER_01"},
	}
	seg := interfaces.TranscriptSegment{Start: 0, End: 4, Text: "你好嗎我很好", Words: []interfaces.TranscriptWord{
		w(0.1, 0.5, "你"), w(0.5, 0.9, "好"), w(0.9, 1.5, "嗎"),
		w(2.1, 2.6, "我"), w(2.6, 3.1, "很"), w(3.1, 3.8, "好"),
	}}
	out := splitSegmentsBySpeaker([]interfaces.TranscriptSegment{seg}, diar, "zh", overlapBest)
	if len(out) != 2 {
		t.Fatalf("want 2 segments, got %d: %+v", len(out), out)
	}
	if out[0].Text != "你好嗎" || *out[0].Speaker != "SPEAKER_00" || out[0].Start != 0 {
		t.Errorf("first segment wrong: %+v", out[0])
	}
	if out[1].Text != "我很好" || *out[1].Speaker != "SPEAKER_01" || out[1].End != 4 || out[1].Start != 2.1 {
		t.Errorf("second segment wrong: %+v", out[1])
	}
	if out[0].Words != nil || out[1].Words != nil {
		t.Error("word timings must not leak into output segments")
	}
}

func TestSplitSegmentsBySpeakerAbsorbsBlipsAndUntimedWords(t *testing.T) {
	diar := []interfaces.DiarizationSegment{
		{Start: 0, End: 1.0, Speaker: "SPEAKER_00"},
		{Start: 1.0, End: 1.3, Speaker: "SPEAKER_01"}, // one-character blip
		{Start: 1.3, End: 5.0, Speaker: "SPEAKER_00"},
	}
	seg := interfaces.TranscriptSegment{Start: 0, End: 5, Words: []interfaces.TranscriptWord{
		w(0.1, 0.5, "今"), w(0.5, 0.9, "天"), w(1.05, 1.25, "我"),
		w(-1, -1, "3"), // digits often have no alignment
		w(1.4, 2.0, "點"), w(2.0, 2.5, "開"), w(2.5, 3.0, "會"),
	}}
	out := splitSegmentsBySpeaker([]interfaces.TranscriptSegment{seg}, diar, "zh", overlapBest)
	if len(out) != 1 {
		t.Fatalf("blip should be absorbed, got %d segments: %+v", len(out), out)
	}
	if *out[0].Speaker != "SPEAKER_00" {
		t.Errorf("speaker = %s", *out[0].Speaker)
	}
	if out[0].Text != "" && out[0].Text != seg.Text {
		t.Errorf("unsplit segment should keep original text, got %q", out[0].Text)
	}
}

func TestSplitSegmentsBySpeakerKeepsSentenceTailWithPreviousSpeaker(t *testing.T) {
	// 「你是看報表對不對」: the last 對 overlaps the next speaker's turn by timing.
	diar := []interfaces.DiarizationSegment{
		{Start: 0, End: 2.3, Speaker: "SPEAKER_00"},
		{Start: 2.3, End: 5.0, Speaker: "SPEAKER_05"},
	}
	seg := interfaces.TranscriptSegment{Start: 0, End: 5, Words: []interfaces.TranscriptWord{
		w(0.1, 0.4, "你"), w(0.4, 0.7, "是"), w(0.7, 1.0, "看"), w(1.0, 1.3, "報"), w(1.3, 1.6, "表"),
		w(1.6, 1.9, "對"), w(1.9, 2.2, "不"), w(2.25, 2.6, "對"),
		w(3.0, 3.4, "有"), w(3.4, 3.8, "啊"), w(3.8, 4.2, "我"), w(4.2, 4.6, "有"),
	}}
	out := splitSegmentsBySpeaker([]interfaces.TranscriptSegment{seg}, diar, "zh", overlapBest)
	if len(out) != 2 || out[0].Text != "你是看報表對不對" || out[1].Text != "有啊我有" {
		t.Fatalf("unexpected split: %+v", out)
	}
}

func TestSplitSegmentsBySpeakerAbsorbsStretchedLoneWord(t *testing.T) {
	// 「檔案都存起」「來」: the stretched 來 (1.4 s) must stay with the sentence.
	diar := []interfaces.DiarizationSegment{
		{Start: 0, End: 2.0, Speaker: "SPEAKER_00"},
		{Start: 2.0, End: 3.6, Speaker: "SPEAKER_05"},
		{Start: 3.6, End: 6.0, Speaker: "SPEAKER_00"},
	}
	seg := interfaces.TranscriptSegment{Start: 0, End: 6, Words: []interfaces.TranscriptWord{
		w(0.1, 0.5, "都"), w(0.5, 0.9, "存"), w(0.9, 1.9, "起"), w(2.1, 3.5, "來"),
		w(3.7, 4.1, "對"), w(4.1, 4.5, "就"), w(4.5, 4.9, "是"),
	}}
	out := splitSegmentsBySpeaker([]interfaces.TranscriptSegment{seg}, diar, "zh", overlapBest)
	if len(out) != 1 || *out[0].Speaker != "SPEAKER_00" {
		t.Fatalf("lone stretched word should be absorbed: %+v", out)
	}
}

func TestMoveLeadingPunctuationAcrossSpeakers(t *testing.T) {
	a, b := "SPEAKER_00", "SPEAKER_01"
	segs := []interfaces.TranscriptSegment{
		{Text: "還有報名系統的進度", Speaker: &a},
		{Text: "。好的,我先報告", Speaker: &b},
		{Text: "?大概三天", Speaker: &b}, // same speaker: leave as is
	}
	moveLeadingPunctuation(segs)
	if segs[0].Text != "還有報名系統的進度。" || segs[1].Text != "好的,我先報告" || segs[2].Text != "?大概三天" {
		t.Fatalf("unexpected: %q %q %q", segs[0].Text, segs[1].Text, segs[2].Text)
	}
}

func TestSplitSegmentsBySpeakerKeepsSegmentsWithoutWords(t *testing.T) {
	diar := []interfaces.DiarizationSegment{{Start: 0, End: 10, Speaker: "SPEAKER_03"}}
	seg := interfaces.TranscriptSegment{Start: 1, End: 3, Text: "no words here"}
	out := splitSegmentsBySpeaker([]interfaces.TranscriptSegment{seg}, diar, "en", overlapBest)
	if len(out) != 1 || out[0].Text != "no words here" || *out[0].Speaker != "SPEAKER_03" {
		t.Fatalf("unexpected: %+v", out)
	}
}

func TestSplitSegmentsBySpeakerJoinsLatinWithSpaces(t *testing.T) {
	diar := []interfaces.DiarizationSegment{
		{Start: 0, End: 2, Speaker: "A"},
		{Start: 2, End: 4, Speaker: "B"},
	}
	seg := interfaces.TranscriptSegment{Start: 0, End: 4, Words: []interfaces.TranscriptWord{
		w(0.1, 0.8, "hello"), w(0.8, 1.5, "there"), w(2.1, 2.9, "good"), w(2.9, 3.6, "morning"),
	}}
	out := splitSegmentsBySpeaker([]interfaces.TranscriptSegment{seg}, diar, "en", overlapBest)
	if len(out) != 2 || out[0].Text != "hello there" || out[1].Text != "good morning" {
		t.Fatalf("unexpected: %+v", out)
	}
}

func TestWhisperXDoesNotDiarizeWhenSeparateDiarizerChosen(t *testing.T) {
	u := &UnifiedTranscriptionService{}
	four := 4
	p := models.WhisperXParams{Model: "medium", Diarize: true, DiarizeModel: DiarizeSherpa, MaxSpeakers: &four}
	wx := u.convertToWhisperXParams(p)
	if wx["diarize"] != false {
		t.Errorf("whisperx diarize = %v, want false", wx["diarize"])
	}
	if _, ok := wx["diarize_model"]; ok {
		t.Error("diarize_model must not be passed to whisperx")
	}
	sh := u.convertToSherpaParams(p)
	if sh["num_speakers"] != 4 {
		t.Errorf("num_speakers = %v, want 4", sh["num_speakers"])
	}
	if !u.transcriptionIncludesDiarization(ModelWhisperX, models.WhisperXParams{Diarize: true, DiarizeModel: "pyannote"}) {
		t.Error("pyannote via whisperx should still run inside whisperx")
	}
	if u.transcriptionIncludesDiarization(ModelWhisperX, p) {
		t.Error("sherpa must run as a separate step")
	}
	if _, dia, _ := u.selectModels(p); dia != ModelSherpa {
		t.Errorf("diarization model = %s, want %s", dia, ModelSherpa)
	}
}
