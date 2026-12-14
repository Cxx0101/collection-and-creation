package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"sparkstudio/backend/internal/ai"
)

func TestClonePhotoSourceErrorAlwaysBlocksMissingOriginalImages(t *testing.T) {
	for _, count := range []int{0, 3} {
		err := clonePhotoSourceError(count)
		if err == nil {
			t.Fatalf("image url count %d must not allow a plan without original images", count)
		}
		if !strings.Contains(err.Error(), "原帖") {
			t.Fatalf("error should explain the missing original post: %v", err)
		}
	}
}

func TestSplitCloneStoryboardRangesSplitsAnUncutLongTake(t *testing.T) {
	ranges := splitCloneStoryboardRanges([]cloneClipRange{{Start: 0, End: 29.72}})
	if len(ranges) != 6 {
		t.Fatalf("expected six storyboard segments, got %d: %+v", len(ranges), ranges)
	}
	if ranges[0].Start != 0 || ranges[len(ranges)-1].End != 29.72 || ranges[0].ContinuesShot {
		t.Fatalf("expected full coverage starting at zero: %+v", ranges)
	}
	for index, clipped := range ranges {
		if index > 0 {
			if !clipped.ContinuesShot || clipped.Start != ranges[index-1].End {
				t.Fatalf("segment %d must continue the same shot: %+v", index+1, ranges)
			}
		}
		if clipped.End-clipped.Start > 5.1 || clipped.End-clipped.Start < 4.9 {
			t.Fatalf("segment %d should be about five seconds: %+v", index+1, clipped)
		}
	}
}

func TestSplitCloneStoryboardRangesKeepsRealCuts(t *testing.T) {
	ranges := splitCloneStoryboardRanges([]cloneClipRange{{Start: 0, End: 3}, {Start: 3, End: 13}})
	if len(ranges) != 3 {
		t.Fatalf("expected split only for the long second shot, got %+v", ranges)
	}
	if ranges[0] != (cloneClipRange{Start: 0, End: 3}) {
		t.Fatalf("short shot must stay intact: %+v", ranges[0])
	}
	if ranges[1].Start != 3 || ranges[1].ContinuesShot || !ranges[2].ContinuesShot {
		t.Fatalf("expected the new real shot to start a fresh segment: %+v", ranges)
	}
}

func TestCloneEvidencePositionsKeepsOneFramePerLongStoryboard(t *testing.T) {
	ranges := make([]cloneClipRange, 30)
	for index := range ranges {
		ranges[index] = cloneClipRange{Start: float64(index) * 5, End: float64(index+1) * 5}
	}
	positions := cloneEvidencePositions(ranges)
	if len(positions) != len(ranges) {
		t.Fatalf("positions = %d, ranges = %d", len(positions), len(ranges))
	}
	for index, frames := range positions {
		if len(frames) != 1 {
			t.Fatalf("segment %d should keep one frame, got %d", index+1, len(frames))
		}
		if frames[0] <= ranges[index].Start || frames[0] >= ranges[index].End {
			t.Fatalf("frame outside segment %d: %+v", index+1, frames)
		}
	}
}

func TestCloneEvidencePositionsAddsSecondFrameWithinBudget(t *testing.T) {
	ranges := []cloneClipRange{
		{Start: 0, End: 5},
		{Start: 5, End: 7},
		{Start: 7, End: 12},
	}
	positions := cloneEvidencePositions(ranges)
	total := 0
	for _, frames := range positions {
		total += len(frames)
	}
	if total != 6 {
		t.Fatalf("expected two frames per segment for a short video, got %d", total)
	}
	for index, frames := range positions {
		if len(frames) != 2 {
			t.Fatalf("segment %d should keep two frames, got %+v", index+1, frames)
		}
	}
}

func TestCloneAnalysisBatchesCoverEverySceneInOrder(t *testing.T) {
	batches := cloneAnalysisBatches(14, cloneAnalysisBatchSize)
	if len(batches) != 3 {
		t.Fatalf("batches = %+v", batches)
	}
	next := 0
	for _, batch := range batches {
		if batch[0] != next || batch[1] <= batch[0] {
			t.Fatalf("batch does not continue at scene %d: %+v", next, batch)
		}
		next = batch[1]
	}
	if next != 14 {
		t.Fatalf("last batch ends at %d", next)
	}
}

func TestMergeCloneBatchResultsRenumbersAndJoinsSummaries(t *testing.T) {
	merged := mergeCloneBatchResults([]cloneAnalyzeResult{
		{
			Title: "保温杯拆解", Summary: "开场展示杯身",
			Scenes: []cloneAnalyzeScene{{Index: 1, Description: "第一段"}, {Index: 2, Description: "第二段"}},
		},
		{
			Title: "保温杯拆解", Summary: "随后演示开盖",
			Scenes: []cloneAnalyzeScene{{Index: 1, Description: "第三段"}, {Index: 2, Description: "第四段"}},
		},
	})
	if len(merged.Scenes) != 4 || merged.Scenes[2].Index != 3 {
		t.Fatalf("scenes not merged in order: %+v", merged.Scenes)
	}
	if merged.Summary != "开场展示杯身；随后演示开盖" {
		t.Fatalf("summary = %q", merged.Summary)
	}
}

func TestCloneVideoBatchPromptOnlyRequestsAssignedRanges(t *testing.T) {
	media := cloneAnalysisMedia{
		SourceDuration: 20,
		Ranges: []cloneClipRange{
			{Start: 0, End: 5},
			{Start: 5, End: 10, ContinuesShot: true},
			{Start: 10, End: 15, ContinuesShot: true},
			{Start: 15, End: 20, ContinuesShot: true},
		},
	}
	system, prompt := buildCloneSourceVideoBatchPrompt(media, []string{"参考图 1–2", "参考图 3–4"}, 2, 2)
	if !strings.Contains(system, "只分析全片中的一段连续分镜") || !strings.Contains(prompt, "第 3–4 段") {
		t.Fatalf("batch prompt does not identify its range:\n%s\n%s", system, prompt)
	}
	if !strings.Contains(prompt, "本批首段延续上一段同一镜头") || strings.Contains(prompt, "第5段") {
		t.Fatalf("batch prompt leaked other ranges:\n%s", prompt)
	}
}

func TestAnalyzeCloneVideoInBatchesMergesProviderResults(t *testing.T) {
	batchRange := regexp.MustCompile(`第 (\d+)–(\d+) 段`)
	var calls int
	var callsMu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var payload map[string]interface{}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		callsMu.Lock()
		calls++
		batchNumber := calls
		callsMu.Unlock()
		messages := payload["messages"].([]interface{})
		content := messages[1].(map[string]interface{})["content"].([]interface{})
		prompt := content[0].(map[string]interface{})["text"].(string)
		match := batchRange.FindStringSubmatch(prompt)
		if len(match) != 3 {
			t.Fatalf("prompt has no batch range: %s", prompt)
		}
		var start, end int
		_, _ = fmt.Sscanf(match[1], "%d", &start)
		_, _ = fmt.Sscanf(match[2], "%d", &end)
		scenes := make([]map[string]interface{}, 0, end-start+1)
		for index := 1; index <= end-start+1; index++ {
			scenes = append(scenes, map[string]interface{}{
				"index": index, "title": "段", "description": fmt.Sprintf("第 %d 批第 %d 段", batchNumber, index),
				"prompt": "目标产品画面", "camera": "固定", "shootingSetup": "桌面", "production": "live_action",
			})
		}
		encoded, _ := json.Marshal(map[string]interface{}{
			"title": "测试片", "summary": fmt.Sprintf("第 %d 批节奏", batchNumber), "scenes": scenes,
		})
		_ = json.NewEncoder(response).Encode(map[string]interface{}{
			"choices": []interface{}{map[string]interface{}{
				"finish_reason": "stop", "message": map[string]interface{}{"content": string(encoded)},
			}},
		})
	}))
	defer server.Close()

	ranges := make([]cloneClipRange, 12)
	refs := make([][]ai.Reference, 12)
	for index := range ranges {
		ranges[index] = cloneClipRange{Start: float64(index), End: float64(index + 1)}
		refs[index] = []ai.Reference{{Kind: "image", MIME: "image/jpeg", Data: []byte{byte(index)}}}
	}
	serverAPI := &Server{}
	result, err := serverAPI.analyzeCloneVideoInBatches(context.Background(), ai.Provider{
		Protocol: "openai", BaseURL: server.URL, Model: "vision-test",
	}, &cloneAnalyzeReq{Platform: "douyin", Mode: "video"}, cloneAnalysisMedia{
		SourceDuration: 12, Ranges: ranges, RangeFrameRefs: refs,
	})
	if err != nil {
		t.Fatalf("analyzeCloneVideoInBatches: %v", err)
	}
	callsMu.Lock()
	callCount := calls
	callsMu.Unlock()
	if callCount != 2 || len(result.Scenes) != 12 {
		t.Fatalf("calls = %d, scenes = %d", callCount, len(result.Scenes))
	}
	for index, scene := range result.Scenes {
		if scene.Index != index+1 {
			t.Fatalf("scene %d index = %d", index, scene.Index)
		}
	}
	if result.Summary == "" || !strings.Contains(result.Summary, "第 1 批节奏") || !strings.Contains(result.Summary, "第 2 批节奏") {
		t.Fatalf("summary = %q", result.Summary)
	}
}

func TestParseCloneAnalyzeResultNormalizesScenes(t *testing.T) {
	value := `{"title":"冲锋衣复刻方案","scenes":[{"description":"开场"},{"description":"卖点"},{"description":"结尾"}],"copywriting":["第一句","第二句"]}`
	result, err := parseCloneAnalyzeResult(value, "douyin", "video", 0)
	if err != nil {
		t.Fatalf("parse result: %v", err)
	}
	if result.Platform != "douyin" || result.Mode != "video" {
		t.Fatalf("unexpected platform/mode: %q/%q", result.Platform, result.Mode)
	}
	if len(result.Scenes) != 3 {
		t.Fatalf("expected 3 scenes, got %d", len(result.Scenes))
	}
	for index, scene := range result.Scenes {
		if scene.Index != index+1 {
			t.Fatalf("scene %d index = %d", index, scene.Index)
		}
		if scene.Title == "" || scene.Time == "" {
			t.Fatalf("scene %d missing fallback title/time: %+v", index, scene)
		}
	}
}

func TestParseCloneAnalyzeResultRejectsInvalidSceneCount(t *testing.T) {
	value := `{"title":"不足","scenes":[{"description":"只有一镜"}],"copywriting":["文案"]}`
	if _, err := parseCloneAnalyzeResult(value, "xiaohongshu", "photo", 0); err == nil {
		t.Fatal("expected invalid scene count to fail")
	}
}

func TestParseCloneAnalyzeResultKeepsTimedShotFields(t *testing.T) {
	value := `{"title":"复刻","summary":"原片节奏","scenes":[
		{"index":1,"start":0,"end":2.5,"time":"0.0–2.5s","title":"开场","description":"商品入画","camera":"固定中景","prompt":"镜头提示","onscreenText":"原片字","production":"ai_video"}
	],"copywriting":["标题","正文"]}`
	result, err := parseCloneAnalyzeResult(value, "douyin", "video", 1)
	if err != nil {
		t.Fatalf("parse result: %v", err)
	}
	if len(result.Scenes) != 1 {
		t.Fatalf("expected 1 scene, got %d", len(result.Scenes))
	}
	scene := result.Scenes[0]
	if scene.Start != 0 || scene.End != 2.5 || scene.Camera != "固定中景" || scene.Production != "ai_video" {
		t.Fatalf("timed fields not preserved: %+v", scene)
	}
	if result.Summary != "原片节奏" {
		t.Fatalf("summary not preserved: %q", result.Summary)
	}
}

func TestParseCloneAnalyzeResultKeepsPhotoPagePlan(t *testing.T) {
	value := `{"title":"图文复刻","scenes":[
		{"index":1,"title":"封面","description":"商品居中","prompt":"封面提示","layout":"三分法","shootingSetup":"木质桌面","lighting":"左侧柔光","textLayout":"左上留白","aiKeywords":"soft light"},
		{"index":2,"title":"细节","description":"杯盖特写","prompt":"细节提示"},
		{"index":3,"title":"收尾","description":"使用场景","prompt":"场景提示"}
	],"copywriting":["标题","正文"]}`
	result, err := parseCloneAnalyzeResult(value, "xiaohongshu", "photo", 0)
	if err != nil {
		t.Fatalf("parse result: %v", err)
	}
	scene := result.Scenes[0]
	if scene.Layout != "三分法" || scene.ShootingSetup != "木质桌面" ||
		scene.Lighting != "左侧柔光" || scene.TextLayout != "左上留白" ||
		scene.AIKeywords != "soft light" {
		t.Fatalf("photo page plan not preserved: %+v", scene)
	}
}
