package transcription

import (
	"strings"

	"scriberr/internal/transcription/interfaces"
)

// TOP: split transcript segments at speaker changes.
//
// WhisperX segments can run for a minute or more, so labelling each whole segment
// with its majority speaker loses most turn-taking in a meeting. When word timings
// are available, each word gets the speaker with the most overlap and the segment is
// cut wherever the speaker changes. Blips of one or two short words are absorbed into
// the surrounding speaker so the transcript does not flicker between speakers.

const (
	blipMaxWords    = 2
	blipMaxDuration = 1.0 // seconds; applies to two-word runs (a lone word is always a blip)
)

type speakerRun struct {
	speaker string
	words   []interfaces.TranscriptWord
}

// splitSegmentsBySpeaker returns segments cut at speaker changes. Segments without
// word timings keep their text and get the majority speaker for their whole span.
func splitSegmentsBySpeaker(segments []interfaces.TranscriptSegment, diar []interfaces.DiarizationSegment, language string, best func(start, end float64, diar []interfaces.DiarizationSegment) string) []interfaces.TranscriptSegment {
	joiner := " "
	if isCJK(language) {
		joiner = ""
	}

	out := make([]interfaces.TranscriptSegment, 0, len(segments))
	for _, seg := range segments {
		runs := wordRuns(seg.Words, diar, best)
		if len(runs) <= 1 {
			merged := seg
			merged.Words = nil
			if sp := best(seg.Start, seg.End, diar); sp != "" {
				merged.Speaker = &sp
			} else if len(runs) == 1 && runs[0].speaker != "" {
				sp := runs[0].speaker
				merged.Speaker = &sp
			}
			out = append(out, merged)
			continue
		}
		for i, run := range runs {
			start, end := runBounds(run.words)
			if i == 0 || start < 0 {
				start = seg.Start
			}
			if i == len(runs)-1 || end < 0 {
				end = seg.End
			}
			texts := make([]string, 0, len(run.words))
			for _, w := range run.words {
				texts = append(texts, strings.TrimSpace(w.Word))
			}
			piece := interfaces.TranscriptSegment{
				Start:    start,
				End:      end,
				Text:     strings.TrimSpace(strings.Join(texts, joiner)),
				Language: seg.Language,
			}
			if run.speaker != "" {
				sp := run.speaker
				piece.Speaker = &sp
			}
			out = append(out, piece)
		}
	}
	moveLeadingPunctuation(out)
	return out
}

// sentenceEndPunctuation ends the previous sentence even when WhisperX puts it at the
// start of the next segment (「。好的」 -> previous 「…進度。」 + 「好的」).
const sentenceEndPunctuation = "。，、；：？！,.;:?!…"

// moveLeadingPunctuation moves punctuation at the start of a segment onto the end of the
// segment before it, but only across a speaker change where it is clearly misplaced.
func moveLeadingPunctuation(segs []interfaces.TranscriptSegment) {
	for i := 1; i < len(segs); i++ {
		prev, cur := &segs[i-1], &segs[i]
		if prev.Speaker == nil || cur.Speaker == nil || *prev.Speaker == *cur.Speaker {
			continue
		}
		trimmed := strings.TrimLeft(cur.Text, sentenceEndPunctuation+" ")
		if lead := strings.TrimSpace(cur.Text[:len(cur.Text)-len(trimmed)]); lead != "" && trimmed != "" {
			prev.Text = strings.TrimRight(prev.Text, " ") + lead
			cur.Text = trimmed
		}
	}
}

// wordRuns groups consecutive words by speaker. Words without timings (-1) take the
// speaker of the word before them (or after, at the start of the segment).
func wordRuns(words []interfaces.TranscriptWord, diar []interfaces.DiarizationSegment, best func(start, end float64, diar []interfaces.DiarizationSegment) string) []speakerRun {
	if len(words) == 0 {
		return nil
	}
	speakers := make([]string, len(words))
	for i, w := range words {
		if w.Start >= 0 && w.End >= w.Start {
			speakers[i] = best(w.Start, w.End, diar)
		}
	}
	// Fill untimed / unmatched words from neighbours.
	last := ""
	for i := range speakers {
		if speakers[i] == "" {
			speakers[i] = last
		} else {
			last = speakers[i]
		}
	}
	next := ""
	for i := len(speakers) - 1; i >= 0; i-- {
		if speakers[i] == "" {
			speakers[i] = next
		} else {
			next = speakers[i]
		}
	}

	snapTurnsToPauses(words, speakers)
	runs := groupRuns(words, speakers)
	// Absorb short blips into the run before them (or after, at the start). A blip at a
	// turn boundary is almost always the tail of the previous sentence whose timing ran
	// into the next speaker (e.g. 「對不」|「對」), so the previous speaker keeps it.
	for changed := true; changed && len(runs) > 1; {
		changed = false
		for i, run := range runs {
			if !isBlip(run) {
				continue
			}
			if i > 0 {
				runs[i].speaker = runs[i-1].speaker
			} else {
				runs[i].speaker = runs[1].speaker
			}
			runs = regroup(runs)
			changed = true
			break
		}
	}
	return runs
}

// snapTurnsSearch is how many words either side of a speaker change are considered
// when moving the cut to the longest pause.
const snapTurnsSearch = 2

// snapTurnsToPauses moves each speaker change to the longest pause within a couple of
// words. Speakers hand over at pauses, while word timings near a turn often bleed a
// character into the other speaker (e.g. 「對不」|「對有啊」 -> 「對不對」|「有啊」).
func snapTurnsToPauses(words []interfaces.TranscriptWord, speakers []string) {
	gap := func(j int) float64 { // pause before word j
		if j <= 0 || j >= len(words) || words[j].Start < 0 || words[j-1].End < 0 {
			return -1
		}
		return words[j].Start - words[j-1].End
	}
	for i := 1; i < len(words); i++ {
		if speakers[i] == speakers[i-1] {
			continue
		}
		before, after := speakers[i-1], speakers[i]
		cut, best := i, gap(i)
		for j := i - snapTurnsSearch; j <= i+snapTurnsSearch; j++ {
			if j <= 0 || j >= len(words) || j == i {
				continue
			}
			// Only move across words that belong to the side being shortened.
			lo, hi, owner := j, i, before
			if j > i {
				lo, hi, owner = i, j, after
			}
			ok := true
			for k := lo; k < hi; k++ {
				if speakers[k] != owner {
					ok = false
					break
				}
			}
			if ok && gap(j) > best {
				cut, best = j, gap(j)
			}
		}
		if cut == i {
			continue
		}
		if cut < i {
			for k := cut; k < i; k++ { // tail of before's stretch moves to after
				speakers[k] = after
			}
		} else {
			for k := i; k < cut; k++ { // head of after's stretch moves to before
				speakers[k] = before
			}
			i = cut
		}
	}
}

func groupRuns(words []interfaces.TranscriptWord, speakers []string) []speakerRun {
	var runs []speakerRun
	for i, w := range words {
		if len(runs) == 0 || runs[len(runs)-1].speaker != speakers[i] {
			runs = append(runs, speakerRun{speaker: speakers[i]})
		}
		runs[len(runs)-1].words = append(runs[len(runs)-1].words, w)
	}
	return runs
}

func regroup(runs []speakerRun) []speakerRun {
	out := []speakerRun{runs[0]}
	for _, r := range runs[1:] {
		if out[len(out)-1].speaker == r.speaker {
			out[len(out)-1].words = append(out[len(out)-1].words, r.words...)
		} else {
			out = append(out, r)
		}
	}
	return out
}

func isBlip(run speakerRun) bool {
	if len(run.words) > blipMaxWords {
		return false
	}
	// Alignment stretches the last character before a pause, so a lone word is a blip
	// whatever its duration (e.g. 「起」|「來」 split off with a >0.6 s 「來」).
	if len(run.words) == 1 {
		return true
	}
	start, end := runBounds(run.words)
	return start < 0 || end < 0 || end-start <= blipMaxDuration
}

// runBounds returns the first start and last end among timed words (-1 when none).
func runBounds(words []interfaces.TranscriptWord) (float64, float64) {
	start, end := -1.0, -1.0
	for _, w := range words {
		if w.Start >= 0 {
			if start < 0 {
				start = w.Start
			}
			end = w.End
		}
	}
	return start, end
}

func isCJK(language string) bool {
	switch strings.ToLower(language) {
	case "zh", "ja", "ko", "yue", "chinese", "japanese", "korean", "cantonese":
		return true
	}
	return false
}
