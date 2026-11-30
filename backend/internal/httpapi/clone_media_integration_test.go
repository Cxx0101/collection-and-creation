package httpapi

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCloneMediaPipelineWithFFmpeg(t *testing.T) {
	if _, err := exec.LookPath(ffmpegBinary()); err != nil {
		t.Skip("ffmpeg not available")
	}
	dir := t.TempDir()
	clips := make([]string, 0, 3)
	colors := []string{"black", "white", "black"}
	for index, color := range colors {
		path := filepath.Join(dir, string(rune('a'+index))+".mp4")
		cmd := exec.Command(ffmpegBinary(),
			"-y", "-hide_banner", "-loglevel", "error",
			"-f", "lavfi", "-i", "color=c="+color+":s=320x568:d=2:r=30",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", path,
		)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create %s clip: %v %s", color, err, output)
		}
		clips = append(clips, path)
	}
	final := filepath.Join(dir, "final.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := concatCloneVideos(ctx, clips, final); err != nil {
		t.Fatalf("concat clips: %v", err)
	}
	probe, err := probeCloneVideo(ctx, final)
	if err != nil {
		t.Fatalf("probe final: %v", err)
	}
	if probe.Duration < 5.5 || probe.Duration > 6.5 {
		t.Fatalf("unexpected duration: %.2f", probe.Duration)
	}
	ranges, err := detectCloneShots(ctx, final, probe.Duration)
	if err != nil || len(ranges) != 3 {
		t.Fatalf("expected three actual shots, got %+v: %v", ranges, err)
	}
	single, err := detectCloneShots(ctx, clips[0], 2)
	if err != nil || len(single) != 1 {
		t.Fatalf("an uncut video must stay a single shot, got %+v: %v", single, err)
	}
	frame := filepath.Join(dir, "frame.jpg")
	if err := extractCloneFrame(ctx, final, 3.0, frame); err != nil {
		t.Fatalf("extract frame: %v", err)
	}
	if info, err := os.Stat(frame); err != nil || info.Size() == 0 {
		t.Fatalf("frame not written: %v", err)
	}
	reference := filepath.Join(dir, "reference.mp4")
	if err := prepareCloneMotionReference(ctx, final, reference, 4, 15); err != nil {
		t.Fatal(err)
	}
	probe, err = probeCloneVideo(ctx, reference)
	if err != nil || probe.Duration < 3.99 || probe.Duration > 4.01 || probe.HasAudio || probe.Width*probe.Height < 407696 {
		t.Fatalf("expected four silent seconds at an accepted reference size: %+v, %v", probe, err)
	}
}
