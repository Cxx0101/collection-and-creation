package httpapi

import (
	"strings"
	"testing"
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
