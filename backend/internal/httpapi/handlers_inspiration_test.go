package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"sparkstudio/backend/internal/ai"
	"sparkstudio/backend/internal/models"
)

func TestSingleImageInspirationMedia(t *testing.T) {
	previous := []models.InspirationMedia{
		{Key: "inspirations/cover.png", MimeType: "image/png"},
		{Key: "inspirations/detail.png", MimeType: "image/png"},
		{Key: "clip.mp4", MimeType: "video/mp4"},
	}

	media, err := prepareInspirationMedia("single_image", previous, []string{"cover.png"}, nil)
	if err != nil || len(media) != 1 || media[0] != previous[0] {
		t.Fatalf("expected one retained image, got %v, %v", media, err)
	}
	if _, err := prepareInspirationMedia("single_image", previous, []string{"cover.png", "detail.png"}, nil); err == nil {
		t.Fatal("single-image inspiration accepted two images")
	}
	if _, err := prepareInspirationMedia("single_image", previous, []string{"clip.mp4"}, nil); err == nil {
		t.Fatal("single-image inspiration accepted a video")
	}
	if tool := inspirationMediaKind("single_image"); tool != "image" {
		t.Fatalf("expected the image tool for single-image inspiration, got %q", tool)
	}
}

func TestInspirationAnalysisReferencesFromUploads(t *testing.T) {
	for _, binary := range []string{ffmpegBinary(), ffprobeBinary()} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("%s is unavailable: %v", binary, err)
		}
	}
	landscape, portrait := new(bytes.Buffer), new(bytes.Buffer)
	if err := png.Encode(landscape, image.NewRGBA(image.Rect(0, 0, 64, 36))); err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(portrait, image.NewRGBA(image.Rect(0, 0, 36, 64))); err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(t.TempDir(), "sample.mp4")
	output, err := exec.Command(ffmpegBinary(), "-v", "error",
		"-f", "lavfi", "-i", "color=black:size=64x36:rate=8:duration=1.5",
		"-f", "lavfi", "-i", "color=white:size=64x36:rate=8:duration=1.5",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0", "-c:v", "mpeg4", videoPath).CombinedOutput()
	if err != nil {
		t.Fatalf("create test video: %v: %s", err, output)
	}
	video, err := os.ReadFile(videoPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		kind   string
		names  []string
		data   [][]byte
		widths []int
	}{
		{"single_image", []string{"sample.png"}, [][]byte{landscape.Bytes()}, []int{64}},
		{"image", []string{"portrait.png", "landscape.png"}, [][]byte{portrait.Bytes(), landscape.Bytes()}, []int{36, 64}},
		{"video", []string{"sample.mp4"}, [][]byte{video}, nil},
	} {
		t.Run(test.kind, func(t *testing.T) {
			var body bytes.Buffer
			multipartBody := multipart.NewWriter(&body)
			for index, name := range test.names {
				part, err := multipartBody.CreateFormFile("files", name)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := part.Write(test.data[index]); err != nil {
					t.Fatal(err)
				}
			}
			if err := multipartBody.Close(); err != nil {
				t.Fatal(err)
			}
			form, err := multipart.NewReader(&body, multipartBody.Boundary()).ReadForm(1 << 20)
			if err != nil {
				t.Fatal(err)
			}
			defer form.RemoveAll()
			order := make([]string, len(test.names))
			files := form.File["files"]
			media, err := prepareInspirationMedia(test.kind, nil, order, files)
			if err != nil {
				t.Fatal(err)
			}
			references, ranges, err := (&Server{}).inspirationAnalysisReferences(context.Background(), test.kind, media, order, files)
			if err != nil {
				t.Fatal(err)
			}
			if test.kind == "video" {
				if len(ranges) != 2 || ranges[0] != (cloneClipRange{Start: 0, End: 1.5}) ||
					ranges[1] != (cloneClipRange{Start: 1.5, End: 3}) || len(references) != 4 {
					t.Fatalf("expected two timed shots and four frames, got %#v and %d frames", ranges, len(references))
				}
				test.widths = make([]int, len(references))
				for index := range test.widths {
					test.widths[index] = 64
				}
			} else if len(references) != len(test.widths) {
				t.Fatalf("expected %d images, got %d", len(test.widths), len(references))
			}
			for index, reference := range references {
				config, err := jpeg.DecodeConfig(bytes.NewReader(reference.Data))
				if err != nil || config.Width != test.widths[index] || reference.MIME != "image/jpeg" {
					t.Fatalf("unexpected image %d: %v, %v", index+1, config, err)
				}
			}
		})
	}
}

func TestMergeInspirationShotsKeepsWholeTimeline(t *testing.T) {
	ranges := make([]cloneClipRange, 30)
	for index := range ranges {
		ranges[index] = cloneClipRange{Start: float64(index), End: float64(index + 1)}
	}
	merged := mergeInspirationShots(ranges)
	if len(merged) == 0 || len(merged) > inspirationMaxShots || merged[0].Start != 0 || merged[len(merged)-1].End != 30 {
		t.Fatalf("unexpected merged ranges: %#v", merged)
	}
	for index := 1; index < len(merged); index++ {
		if merged[index].Start != merged[index-1].End {
			t.Fatalf("timeline gap between shots %d and %d", index, index+1)
		}
	}
}

func TestGenerateInspirationVideoCopyUsesFramesAndValidatesShots(t *testing.T) {
	references := []ai.Reference{
		{Kind: "image", MIME: "image/jpeg", Data: []byte("shot1-first")},
		{Kind: "image", MIME: "image/jpeg", Data: []byte("shot1-later")},
		{Kind: "image", MIME: "image/jpeg", Data: []byte("shot2-first")},
		{Kind: "image", MIME: "image/jpeg", Data: []byte("shot2-later")},
	}
	ranges := []cloneClipRange{{Start: 0, End: 1.2}, {Start: 1.2, End: 3.5}}
	for _, response := range []string{
		"```json\n{\"title\":\" 产品展示 \",\"style\":\" 暖色柔光 \",\"scenes\":[{\"index\":1,\"description\":\" 产品置于台面 \",\"camera\":\" 缓慢推近 \"},{\"index\":2,\"description\":\" 手部拿起产品 \",\"camera\":\" 固定机位 \",\"transition\":\" 叠化 \"}]}\n```",
		`{"title":"产品展示","style":"暖色柔光","scenes":[{"index":1,"description":"产品置于台面"}]}`,
	} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Messages []struct {
					Content json.RawMessage `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 2 {
				t.Errorf("invalid understanding request: %v", err)
			} else if content := string(request.Messages[1].Content); strings.Count(content, `"type":"image_url"`) != 4 || !strings.Contains(content, "共拆分为 2 个镜头") {
				t.Errorf("expected four images for two storyboard shots, got %s", content)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{
				map[string]any{"message": map[string]string{"content": response}},
			}})
		}))
		result, err := generateInspirationCopy(context.Background(), ai.Provider{Protocol: "ark", BaseURL: upstream.URL, Model: "vision-test"}, "video", references, ranges)
		upstream.Close()
		if strings.Count(response, `"index"`) != 2 {
			if err == nil {
				t.Fatal("expected a storyboard with missing shots to be rejected")
			}
		} else if err != nil || result.Title != "产品展示" ||
			!strings.Contains(result.Prompt, "整体风格：暖色柔光") ||
			!strings.Contains(result.Prompt, "镜头1（0.0–1.2s）：产品置于台面；运镜：缓慢推近") ||
			!strings.Contains(result.Prompt, "镜头2（1.2–3.5s）：手部拿起产品；运镜：固定机位；衔接：叠化") {
			t.Fatalf("unexpected analysis: %+v, %v", result, err)
		}
	}
}

func TestInspirationAnalysisRejectsConcurrentUserRequest(t *testing.T) {
	user := &models.User{ID: 991, Role: "admin", Status: "active"}

	body, writer := io.Pipe()
	defer writer.Close()
	first := httptest.NewRecorder()
	firstContext, _ := gin.CreateTestContext(first)
	firstContext.Set("user", user)
	firstContext.Request = httptest.NewRequest(http.MethodPost, "/admin/inspirations/analyze", body)
	firstContext.Request.Header.Set("Content-Type", "multipart/form-data; boundary=pending")
	done := make(chan struct{})
	go func() {
		defer close(done)
		(&Server{}).AdminAnalyzeInspiration(firstContext)
	}()

	deadline := time.Now().Add(time.Second)
	for {
		if _, running := inspirationAnalysisLocks.Load(user.ID); running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("analysis lock was not acquired")
		}
		time.Sleep(time.Millisecond)
	}
	second := httptest.NewRecorder()
	secondContext, _ := gin.CreateTestContext(second)
	secondContext.Set("user", user)
	secondContext.Request = httptest.NewRequest(http.MethodPost, "/admin/inspirations/analyze", strings.NewReader(""))
	(&Server{}).AdminAnalyzeInspiration(secondContext)
	if second.Code != http.StatusConflict || !strings.Contains(second.Body.String(), "已有解析任务正在进行") {
		t.Fatalf("expected duplicate request to be rejected, got %d: %s", second.Code, second.Body.String())
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("first analysis request did not stop")
	}
	if _, running := inspirationAnalysisLocks.Load(user.ID); running {
		t.Fatal("analysis lock was not released")
	}
}
