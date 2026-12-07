package httpapi

import (
	"strings"
	"testing"

	"sparkstudio/backend/internal/ai"
)

func TestPlanCloneVideoWindowsKeepsShotOrder(t *testing.T) {
	scenes := []cloneSceneInput{
		{Index: 1, Start: 0, End: 3, Description: "开场"},
		{Index: 2, Start: 3, End: 6, Description: "版型"},
		{Index: 3, Start: 6, End: 9, Description: "细节"},
		{Index: 4, Start: 9, End: 12, Description: "上身"},
		{Index: 5, Start: 12, End: 15, Description: "收尾"},
	}
	windows := planCloneVideoWindows(scenes, 15)
	if len(windows) != 1 {
		t.Fatalf("expected one 15s window, got %d", len(windows))
	}
	if len(windows[0].Shots) != 5 {
		t.Fatalf("expected all five shots in the window, got %d", len(windows[0].Shots))
	}
	if windows[0].Shots[2].Description != "细节" {
		t.Fatalf("shot order changed: %+v", windows[0].Shots)
	}
}

func TestPlanCloneVideoWindowsSplitsLongTimeline(t *testing.T) {
	scenes := make([]cloneSceneInput, 0, 10)
	for index := 0; index < 10; index++ {
		scenes = append(scenes, cloneSceneInput{
			Index: index + 1, Start: float64(index * 3), End: float64(index*3 + 3),
			Description: "镜头",
		})
	}
	windows := planCloneVideoWindows(scenes, 30)
	if len(windows) != 2 {
		t.Fatalf("expected two windows, got %d", len(windows))
	}
	if windows[0].End < 4 || windows[0].End > 15 || windows[1].End-windows[1].Start < 4 {
		t.Fatalf("windows are not model-sized: %+v", windows)
	}
}

func TestCloneCutsMatchIgnoresStoryboardSegmentsInsideOneShot(t *testing.T) {
	planned := []cloneSceneInput{
		{Index: 1, Start: 0, End: 5},
		{Index: 2, Start: 5, End: 10, ContinuesShot: true},
		{Index: 3, Start: 10, End: 15, ContinuesShot: true},
	}
	detected := []cloneClipRange{{Start: 0, End: 15}}
	if !cloneCutsMatch(planned, detected) {
		t.Fatal("storyboard segments without a real cut must match one detected shot")
	}
	if cloneCutsMatch(planned, []cloneClipRange{{Start: 0, End: 5}, {Start: 5, End: 15}}) {
		t.Fatal("a new real cut must still be reported")
	}
}

func TestComposeCloneVideoPromptMentionsProductAndShot(t *testing.T) {
	prompt := composeCloneVideoPrompt(
		"冰感防晒衣", "轻薄凉感", "原片节奏",
		cloneVideoWindow{Start: 0, End: 8, Shots: []cloneSceneInput{
			{Index: 1, Start: 0, End: 4, Description: "商品入画", Camera: "固定中景"},
			{Index: 2, Start: 4, End: 8, Description: "面料细节", Camera: "近景推近"},
		}},
		1, 1, 2, 2,
	)
	for _, expected := range []string{"冰感防晒衣", "商品入画", "固定中景", "面料细节", "参考图 1–2", "参考图 3–4", "不生成字幕"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("prompt missing %q:\n%s", expected, prompt)
		}
	}
}

func TestMergeCloneReferencesKeepsPromptRangesContiguous(t *testing.T) {
	product := []ai.Reference{
		{Name: "商品1", Role: "product_reference"},
		{Name: "商品2", Role: "product_reference"},
		{Name: "商品3", Role: "product_reference"},
	}
	source := []ai.Reference{
		{Name: "原片1", Role: "composition_reference"},
		{Name: "原片2", Role: "composition_reference"},
		{Name: "原片3", Role: "composition_reference"},
	}
	merged := mergeCloneReferences(product, source, 4)
	if len(merged) != 4 {
		t.Fatalf("expected four references, got %d", len(merged))
	}
	for index, reference := range merged {
		expected := "product_reference"
		if index >= 2 {
			expected = "composition_reference"
		}
		if reference.Role != expected {
			t.Fatalf("reference %d role = %q, want %q", index, reference.Role, expected)
		}
	}
}

func TestComposeClonePhotoPromptIncludesPagePlan(t *testing.T) {
	prompt := composeClonePhotoPrompt(
		"保温杯", "哑光深蓝", "柔光生活方式",
		cloneSceneInput{
			Index: 1, Title: "封面", Description: "杯身居中",
			Layout: "三分法构图", ShootingSetup: "木质餐桌与杂志",
			Lighting: "左侧柔光", TextLayout: "左上留白",
			AIKeywords: "soft daylight, matte finish",
		},
		1, 4, 2, 2,
	)
	for _, expected := range []string{
		"三分法构图", "木质餐桌与杂志", "左侧柔光", "左上留白",
		"soft daylight, matte finish", "参考图 1–2", "参考图 3–4",
	} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("prompt missing %q:\n%s", expected, prompt)
		}
	}
}
