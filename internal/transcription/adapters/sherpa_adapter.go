package adapters

import (
	"archive/tar"
	"compress/bzip2"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"scriberr/internal/transcription/interfaces"
	"scriberr/pkg/downloader"
	"scriberr/pkg/logger"
)

// TOP: Chinese-friendly speaker diarization with sherpa-onnx.
//
// Same models and settings as the employee system's transcription worker (proven on
// real TOP meetings): pyannote segmentation-3.0 (ONNX, MIT) + 3D-Speaker ERes2Net
// embeddings trained on Mandarin (Apache-2.0). Unlike the pyannote adapter it needs
// no Hugging Face token, and unlike Sortformer it is not limited to 4 speakers.
// Clustering uses the requested speaker count; the auto threshold proved unreliable.

const (
	sherpaSegmentationURL = "https://github.com/k2-fsa/sherpa-onnx/releases/download/speaker-segmentation-models/sherpa-onnx-pyannote-segmentation-3-0.tar.bz2"
	sherpaEmbeddingURL    = "https://github.com/k2-fsa/sherpa-onnx/releases/download/speaker-recongition-models/3dspeaker_speech_eres2net_base_sv_zh-cn_3dspeaker_16k.onnx"
	sherpaSegmentationDir = "sherpa-onnx-pyannote-segmentation-3-0"
	sherpaEmbeddingFile   = "3dspeaker_speech_eres2net_base_sv_zh-cn_3dspeaker_16k.onnx"
	sherpaScriptFile      = "sherpa_diarize.py"
	// Bump when the script changes so existing environments pick up the new version.
	sherpaScriptVersion = "1"
)

// SherpaAdapter implements DiarizationAdapter with sherpa-onnx.
type SherpaAdapter struct {
	*BaseAdapter
	envPath string
}

// NewSherpaAdapter creates the sherpa-onnx diarization adapter.
func NewSherpaAdapter(envPath string) *SherpaAdapter {
	capabilities := interfaces.ModelCapabilities{
		ModelID:            "sherpa",
		ModelFamily:        "sherpa_onnx",
		DisplayName:        "中文講者辨識（sherpa-onnx）",
		Description:        "pyannote segmentation-3.0 + 3D-Speaker Mandarin embeddings; no token required",
		Version:            "1.0.0",
		SupportedLanguages: []string{"*"},
		RequiresGPU:        false,
		MemoryRequirement:  1024,
		Features: map[string]bool{
			"speaker_detection": true,
			"no_token_required": true,
		},
		Metadata: map[string]string{
			"engine":  "sherpa_onnx",
			"license": "MIT (segmentation) / Apache-2.0 (embedding)",
		},
	}

	schema := []interfaces.ParameterSchema{
		{
			Name:        "num_speakers",
			Type:        "int",
			Required:    false,
			Default:     2,
			Min:         &[]float64{1}[0],
			Max:         &[]float64{50}[0],
			Description: "Number of speakers in the recording",
			Group:       "basic",
		},
		{
			Name:        "threads",
			Type:        "int",
			Required:    false,
			Default:     4,
			Min:         &[]float64{1}[0],
			Max:         &[]float64{32}[0],
			Description: "CPU threads",
			Group:       "advanced",
		},
	}

	return &SherpaAdapter{
		BaseAdapter: NewBaseAdapter("sherpa", envPath, capabilities, schema),
		envPath:     envPath,
	}
}

// GetMaxSpeakers returns the maximum number of speakers supported.
func (s *SherpaAdapter) GetMaxSpeakers() int { return 50 }

// GetMinSpeakers returns the minimum number of speakers supported.
func (s *SherpaAdapter) GetMinSpeakers() int { return 1 }

func (s *SherpaAdapter) segmentationModel() string {
	return filepath.Join(s.envPath, sherpaSegmentationDir, "model.onnx")
}

func (s *SherpaAdapter) embeddingModel() string {
	return filepath.Join(s.envPath, sherpaEmbeddingFile)
}

// PrepareEnvironment installs sherpa-onnx, downloads the models and writes the script.
func (s *SherpaAdapter) PrepareEnvironment(ctx context.Context) error {
	logger.Info("Preparing sherpa-onnx diarization environment", "env_path", s.envPath)
	if err := os.MkdirAll(s.envPath, 0755); err != nil {
		return fmt.Errorf("failed to create sherpa directory: %w", err)
	}

	if !CheckEnvironmentReady(s.envPath, "import sherpa_onnx, numpy") {
		if err := s.setupEnvironment(); err != nil {
			return fmt.Errorf("failed to setup sherpa environment: %w", err)
		}
	}
	if err := s.downloadModels(ctx); err != nil {
		return fmt.Errorf("failed to download sherpa models: %w", err)
	}
	if err := s.writeScript(); err != nil {
		return fmt.Errorf("failed to write sherpa script: %w", err)
	}

	s.initialized = true
	logger.Info("sherpa-onnx diarization environment prepared successfully")
	return nil
}

func (s *SherpaAdapter) setupEnvironment() error {
	pyproject := `[project]
name = "sherpa-diarization"
version = "0.1.0"
description = "Speaker diarization with sherpa-onnx (TOP)"
requires-python = ">=3.11"
dependencies = [
    "sherpa-onnx==1.13.8",
    "sherpa-onnx-core==1.13.8",  # ships libonnxruntime.so; uv does not pull it in on its own
    "numpy",
]
`
	if err := os.WriteFile(filepath.Join(s.envPath, "pyproject.toml"), []byte(pyproject), 0644); err != nil {
		return fmt.Errorf("failed to write pyproject.toml: %w", err)
	}
	logger.Info("Installing sherpa-onnx dependencies")
	cmd := exec.Command("uv", "sync", "--native-tls")
	cmd.Dir = s.envPath
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("uv sync failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	// Verify directly (the readiness check caches its earlier failure), so a broken
	// install fails here instead of at the end of a long transcription.
	check := exec.Command("uv", "run", "--native-tls", "--project", s.envPath, "python", "-c", "import sherpa_onnx, numpy")
	if out, err := check.CombinedOutput(); err != nil {
		return fmt.Errorf("sherpa-onnx import failed after install: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *SherpaAdapter) downloadModels(ctx context.Context) error {
	dlCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()

	if !fileLargerThan(s.embeddingModel(), 1<<20) {
		logger.Info("Downloading sherpa embedding model", "path", s.embeddingModel())
		if err := downloader.DownloadFile(dlCtx, sherpaEmbeddingURL, s.embeddingModel()); err != nil {
			return err
		}
		if !fileLargerThan(s.embeddingModel(), 1<<20) {
			return fmt.Errorf("embedding model download looks incomplete")
		}
	}

	if !fileLargerThan(s.segmentationModel(), 1<<20) {
		archive := filepath.Join(s.envPath, sherpaSegmentationDir+".tar.bz2")
		logger.Info("Downloading sherpa segmentation model", "path", archive)
		if err := downloader.DownloadFile(dlCtx, sherpaSegmentationURL, archive); err != nil {
			return err
		}
		if err := extractTarBz2(archive, s.envPath); err != nil {
			return fmt.Errorf("failed to extract segmentation model: %w", err)
		}
		_ = os.Remove(archive)
		if !fileLargerThan(s.segmentationModel(), 1<<20) {
			return fmt.Errorf("segmentation model missing after extraction")
		}
	}
	return nil
}

func fileLargerThan(path string, size int64) bool {
	stat, err := os.Stat(path)
	return err == nil && stat.Size() > size
}

// extractTarBz2 extracts regular files and directories, refusing paths that escape dest.
func extractTarBz2(archivePath, dest string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	root, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	tr := tar.NewReader(bzip2.NewReader(f))
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(root, filepath.Clean(hdr.Name))
		if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry escapes destination: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		}
	}
}

func (s *SherpaAdapter) writeScript() error {
	path := filepath.Join(s.envPath, sherpaScriptFile)
	marker := "# sherpa_diarize version " + sherpaScriptVersion
	if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), marker) {
		return nil
	}
	script := "#!/usr/bin/env python3\n" + marker + "\n" + sherpaDiarizeScript
	return os.WriteFile(path, []byte(script), 0755)
}

// Diarize runs sherpa-onnx and returns speaker turns.
func (s *SherpaAdapter) Diarize(ctx context.Context, input interfaces.AudioInput, params map[string]interface{}, procCtx interfaces.ProcessingContext) (*interfaces.DiarizationResult, error) {
	startTime := time.Now()
	s.LogProcessingStart(input, procCtx)
	defer func() { s.LogProcessingEnd(procCtx, time.Since(startTime), nil) }()

	if err := s.ValidateAudioInput(input); err != nil {
		return nil, fmt.Errorf("invalid audio input: %w", err)
	}
	if err := s.ValidateParameters(params); err != nil {
		return nil, fmt.Errorf("invalid parameters: %w", err)
	}

	tempDir, err := s.CreateTempDirectory(procCtx)
	if err != nil {
		return nil, fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer s.CleanupTempDirectory(tempDir)

	outputFile := filepath.Join(tempDir, "result.json")
	args := []string{
		"run", "--native-tls", "--project", s.envPath, "python", filepath.Join(s.envPath, sherpaScriptFile),
		input.FilePath, outputFile,
		"--segmentation", s.segmentationModel(),
		"--embedding", s.embeddingModel(),
		"--num-speakers", strconv.Itoa(s.GetIntParameter(params, "num_speakers")),
		"--threads", strconv.Itoa(s.GetIntParameter(params, "threads")),
	}

	cmd := exec.CommandContext(ctx, "uv", args...)
	cmd.Env = append(os.Environ(), "PYTHONUNBUFFERED=1")
	logPath := filepath.Join(procCtx.OutputDirectory, "transcription.log")
	if logFile, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
		defer logFile.Close()
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	logger.Info("Executing sherpa-onnx diarization", "num_speakers", s.GetIntParameter(params, "num_speakers"))
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.Canceled {
			return nil, fmt.Errorf("diarization was cancelled")
		}
		logTail, _ := s.ReadLogTail(logPath, 2048)
		return nil, fmt.Errorf("sherpa diarization failed: %w\nLogs:\n%s", err, logTail)
	}

	result, err := parseSherpaResult(outputFile)
	if err != nil {
		return nil, err
	}
	result.ProcessingTime = time.Since(startTime)
	result.ModelUsed = "sherpa-onnx pyannote-seg-3.0 + 3dspeaker-eres2net-zh"
	result.Metadata = s.CreateDefaultMetadata(params)
	logger.Info("sherpa-onnx diarization completed", "segments", len(result.Segments), "speakers", result.SpeakerCount, "processing_time", result.ProcessingTime)
	return result, nil
}

func parseSherpaResult(path string) (*interfaces.DiarizationResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read diarization result: %w", err)
	}
	var raw struct {
		Segments []struct {
			Start   float64 `json:"start"`
			End     float64 `json:"end"`
			Speaker string  `json:"speaker"`
		} `json:"segments"`
		Speakers []string `json:"speakers"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse diarization result: %w", err)
	}
	result := &interfaces.DiarizationResult{
		Segments:     make([]interfaces.DiarizationSegment, 0, len(raw.Segments)),
		Speakers:     raw.Speakers,
		SpeakerCount: len(raw.Speakers),
	}
	for _, seg := range raw.Segments {
		result.Segments = append(result.Segments, interfaces.DiarizationSegment{Start: seg.Start, End: seg.End, Speaker: seg.Speaker, Confidence: 1})
	}
	return result, nil
}

// GetEstimatedProcessingTime: roughly 0.3x real time on the A machine CPU.
func (s *SherpaAdapter) GetEstimatedProcessingTime(input interfaces.AudioInput) time.Duration {
	return time.Duration(float64(input.Duration) * 0.3)
}

const sherpaDiarizeScript = `"""Speaker diarization with sherpa-onnx. Writes {"segments":[{start,end,speaker}],"speakers":[...]}."""
import argparse
import json
import subprocess
import sys

import numpy as np
import sherpa_onnx

SAMPLE_RATE = 16000


def load_audio(path):
    # ffmpeg is in the image; decode any input to 16 kHz mono float32.
    cmd = ["ffmpeg", "-nostdin", "-loglevel", "error", "-i", path, "-ac", "1", "-ar", str(SAMPLE_RATE), "-f", "s16le", "-"]
    raw = subprocess.run(cmd, check=True, stdout=subprocess.PIPE).stdout
    return np.frombuffer(raw, dtype=np.int16).astype(np.float32) / 32768.0


def main():
    p = argparse.ArgumentParser()
    p.add_argument("audio")
    p.add_argument("output")
    p.add_argument("--segmentation", required=True)
    p.add_argument("--embedding", required=True)
    p.add_argument("--num-speakers", type=int, default=2)
    p.add_argument("--threads", type=int, default=4)
    a = p.parse_args()

    config = sherpa_onnx.OfflineSpeakerDiarizationConfig(
        segmentation=sherpa_onnx.OfflineSpeakerSegmentationModelConfig(
            pyannote=sherpa_onnx.OfflineSpeakerSegmentationPyannoteModelConfig(model=a.segmentation),
            num_threads=a.threads,
        ),
        embedding=sherpa_onnx.SpeakerEmbeddingExtractorConfig(model=a.embedding, num_threads=a.threads),
        clustering=sherpa_onnx.FastClusteringConfig(num_clusters=max(1, a.num_speakers), threshold=0.5),
        min_duration_on=0.3,
        min_duration_off=0.5,
    )
    if not config.validate():
        sys.exit("invalid sherpa-onnx config (check model paths)")
    diarizer = sherpa_onnx.OfflineSpeakerDiarization(config)
    samples = load_audio(a.audio)
    print(f"sherpa: {len(samples) / SAMPLE_RATE:.1f}s audio, {a.num_speakers} speakers", flush=True)
    turns = diarizer.process(samples).sort_by_start_time()

    # Label speakers in order of first appearance: SPEAKER_00, SPEAKER_01, ...
    names = {}
    segments = []
    for t in turns:
        if t.speaker not in names:
            names[t.speaker] = "SPEAKER_%02d" % len(names)
        segments.append({"start": round(float(t.start), 3), "end": round(float(t.end), 3), "speaker": names[t.speaker]})
    with open(a.output, "w", encoding="utf-8") as f:
        json.dump({"segments": segments, "speakers": list(names.values())}, f)
    print(f"sherpa: {len(segments)} turns, {len(names)} speakers", flush=True)


if __name__ == "__main__":
    main()
`
