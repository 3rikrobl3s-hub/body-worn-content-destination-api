package media

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type ProbeResult struct {
	DurationMS    int64
	VideoCodec    string
	Container     string
	HasVideo      bool
	Width         int
	Height        int
	FormatName    string
}

type Processor interface {
	Available() bool
	Probe(ctx context.Context, path string) (ProbeResult, error)
	RemuxToMP4(ctx context.Context, inPath, outPath string) error
	ExtractThumbnail(ctx context.Context, inPath, outPath string) error
}

type FFmpeg struct {
	FFmpeg  string
	FFprobe string
}

func New(ffmpegBin, ffprobeBin string) *FFmpeg {
	if ffmpegBin == "" {
		ffmpegBin = "ffmpeg"
	}
	if ffprobeBin == "" {
		ffprobeBin = "ffprobe"
	}
	return &FFmpeg{FFmpeg: ffmpegBin, FFprobe: ffprobeBin}
}

func (f *FFmpeg) Available() bool {
	_, err1 := exec.LookPath(f.FFmpeg)
	_, err2 := exec.LookPath(f.FFprobe)
	return err1 == nil && err2 == nil
}

func (f *FFmpeg) Probe(ctx context.Context, path string) (ProbeResult, error) {
	cmd := exec.CommandContext(ctx, f.FFprobe,
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		path,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return ProbeResult{}, fmt.Errorf("ffprobe: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var raw struct {
		Format struct {
			Duration   string `json:"duration"`
			FormatName string `json:"format_name"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		return ProbeResult{}, err
	}
	out := ProbeResult{FormatName: raw.Format.FormatName, Container: containerFromFormat(raw.Format.FormatName, path)}
	if raw.Format.Duration != "" {
		sec, err := strconv.ParseFloat(raw.Format.Duration, 64)
		if err == nil {
			out.DurationMS = int64(sec * 1000)
		}
	}
	for _, s := range raw.Streams {
		if s.CodecType == "video" {
			out.HasVideo = true
			out.VideoCodec = s.CodecName
			out.Width = s.Width
			out.Height = s.Height
			break
		}
	}
	if !out.HasVideo {
		return out, fmt.Errorf("no video stream")
	}
	return out, nil
}

func (f *FFmpeg) RemuxToMP4(ctx context.Context, inPath, outPath string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, f.FFmpeg,
		"-y", "-i", inPath,
		"-c", "copy",
		"-movflags", "+faststart",
		outPath,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg remux: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (f *FFmpeg) ExtractThumbnail(ctx context.Context, inPath, outPath string) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, f.FFmpeg,
		"-y", "-i", inPath,
		"-frames:v", "1",
		"-q:v", "3",
		outPath,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg thumbnail: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func containerFromFormat(formatName, path string) string {
	n := strings.ToLower(formatName)
	if strings.Contains(n, "mp4") || strings.Contains(n, "isom") || strings.HasSuffix(strings.ToLower(path), ".mp4") {
		return "mp4"
	}
	if strings.Contains(n, "matroska") || strings.HasSuffix(strings.ToLower(path), ".mkv") {
		return "mkv"
	}
	return n
}

// Fake is a test double that records calls and returns configured results.
type Fake struct {
	Avail      bool
	ProbeOut   ProbeResult
	ProbeErr   error
	RemuxErr   error
	ThumbErr   error
	RemuxCalls int
	ThumbCalls int
}

func (f *Fake) Available() bool { return f.Avail }

func (f *Fake) Probe(context.Context, string) (ProbeResult, error) {
	if f.ProbeErr != nil {
		return ProbeResult{}, f.ProbeErr
	}
	if f.ProbeOut.HasVideo || f.ProbeOut.DurationMS > 0 {
		return f.ProbeOut, nil
	}
	return ProbeResult{DurationMS: 1000, VideoCodec: "h264", Container: "mkv", HasVideo: true}, nil
}

func (f *Fake) RemuxToMP4(_ context.Context, _, outPath string) error {
	f.RemuxCalls++
	if f.RemuxErr != nil {
		return f.RemuxErr
	}
	return os.WriteFile(outPath, []byte("ftypisom"), 0o644)
}

func (f *Fake) ExtractThumbnail(_ context.Context, _, outPath string) error {
	f.ThumbCalls++
	if f.ThumbErr != nil {
		return f.ThumbErr
	}
	return os.WriteFile(outPath, []byte("jpeg"), 0o644)
}
