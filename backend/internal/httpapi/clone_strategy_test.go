package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sparkstudio/backend/internal/ai"
)

func TestClonePhotoPlanRequiresTheRequestedPageCount(t *testing.T) {
	value := `{"title":"视觉方案","summary":"统一侧光","photoStrategy":{"hook":"远景","storyStructure":"场景到细节","emotion":"放松","visualMechanism":"留白","cover":{"headline":"山间一角","layout":"左侧留白"}},"scenes":[{"index":1,"title":"封面","description":"远景","layout":"三分法","shootingSetup":"桌面场景","lighting":"侧光","textLayout":"左上留白","aiKeywords":"side light","prompt":"木桌上的商品"}]}`
	result, err := parseCloneAnalyzeResult(value, "xiaohongshu", "photo", 1)
	if err != nil || result.PhotoStrategy == nil || result.Scenes[0].Time != "第 1 页" {
		t.Fatalf("expected a valid one-page plan, got %+v: %v", result, err)
	}
	if _, err := parseCloneAnalyzeResult(value, "xiaohongshu", "photo", 2); err == nil {
		t.Fatal("a missing page must not be substituted with a placeholder")
	}
	if clonePhotoPageCount(1) != 3 || clonePhotoPageCount(9) != 5 {
		t.Fatal("auto page count does not follow the reference rules")
	}
}

func TestClonePhotoCaptionUsesActualGeneratedImagesInOrder(t *testing.T) {
	actualPages := []ai.Reference{
		{Kind: "image", MIME: "image/png", Data: []byte("generated-cover")},
		{Kind: "image", MIME: "image/png", Data: []byte("generated-detail")},
	}
	requests := make(chan map[string]interface{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(response, "invalid request", http.StatusBadRequest)
			return
		}
		requests <- body
		copy := clonePhotoCopy{
			Caption: "木桌上的细节和自然光作为成稿内容。", CoverHeadline: "桌面侧光",
			Keywords: []string{"实拍细节"}, Tags: []string{"细节", "光影", "桌面"},
			Interaction: "你会放在哪儿？", CaptionMechanism: "按成图场景和细节推进",
			TitleVariants: []clonePhotoTitle{
				{Title: "桌面侧光", Angle: "scene", HookWord: "侧光", Mechanism: "场景切入"},
				{Title: "窗边的这束光", Angle: "emotion", HookWord: "窗边", Mechanism: "情绪切入"},
				{Title: "桌边布景指南", Angle: "tips", HookWord: "布景", Mechanism: "技巧切入"},
				{Title: "看清这个细节", Angle: "benefit", HookWord: "细节", Mechanism: "卖点切入"},
				{Title: "木桌上的一角", Angle: "scene", HookWord: "木桌", Mechanism: "空间切入"},
			},
		}
		content, _ := json.Marshal(copy)
		_ = json.NewEncoder(response).Encode(map[string]interface{}{
			"choices": []interface{}{map[string]interface{}{"message": map[string]string{"content": string(content)}}},
		})
	}))
	defer server.Close()
	result, err := generateClonePhotoCopy(context.Background(), ai.Provider{Protocol: "ark", BaseURL: server.URL, Model: "fixture"}, "douyin",
		map[string]interface{}{"sourceTitle": "原帖观察"}, actualPages)
	if err != nil || len(result.TitleVariants) != 5 || result.CoverHeadline != "桌面侧光" {
		t.Fatalf("final caption structure = %+v, err = %v", result, err)
	}
	payload := <-requests
	messages := payload["messages"].([]interface{})
	content := messages[1].(map[string]interface{})["content"].([]interface{})
	if len(content) != 3 {
		t.Fatalf("expected prompt plus two actual pages, got %#v", content)
	}
	for index, expected := range actualPages {
		image := content[index+1].(map[string]interface{})["image_url"].(map[string]interface{})["url"]
		if image != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(expected.Data) {
			t.Fatalf("wrong visual evidence at page %d", index+1)
		}
	}
}

func TestClonePhotoCaptionRetriesInvalidJSON(t *testing.T) {
	var calls int
	var prompts []string
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			http.Error(response, "invalid request", http.StatusBadRequest)
			return
		}
		messages := body["messages"].([]interface{})
		content := messages[1].(map[string]interface{})["content"].([]interface{})
		prompts = append(prompts, content[0].(map[string]interface{})["text"].(string))
		calls++
		response.Header().Set("Content-Type", "application/json")
		if calls == 1 {
			_, _ = response.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"好的，我来写文案。"}}]}`))
			return
		}
		copy := clonePhotoCopy{
			Caption: "成图里的草原和奶白外套。", CoverHeadline: "草原奶白",
			Keywords: []string{"草原穿搭"}, Tags: []string{"草原", "冲锋衣", "穿搭", "户外", "通勤"},
			Interaction: "你会怎么搭？", CaptionMechanism: "按成图场景推进",
			TitleVariants: []clonePhotoTitle{
				{Title: "草原奶白", Angle: "scene", HookWord: "草原", Mechanism: "场景切入"},
				{Title: "别再穿黑了", Angle: "contrast", HookWord: "别", Mechanism: "反差切入"},
				{Title: " packing 指南", Angle: "tips", HookWord: "指南", Mechanism: "技巧切入"},
				{Title: "风吹不透", Angle: "benefit", HookWord: "风", Mechanism: "卖点切入"},
				{Title: "松弛感出门", Angle: "emotion", HookWord: "松弛", Mechanism: "情绪切入"},
			},
		}
		encoded, _ := json.Marshal(copy)
		_ = json.NewEncoder(response).Encode(map[string]interface{}{
			"choices": []interface{}{map[string]interface{}{"finish_reason": "stop", "message": map[string]string{"content": string(encoded)}}},
		})
	}))
	defer server.Close()

	result, err := generateClonePhotoCopy(context.Background(),
		ai.Provider{Protocol: "ark", BaseURL: server.URL, Model: "fixture"}, "xiaohongshu",
		map[string]interface{}{"sourceTitle": "草原日落"},
		[]ai.Reference{{Kind: "image", MIME: "image/jpeg", Data: []byte("page")}})
	if err != nil {
		t.Fatalf("generateClonePhotoCopy: %v", err)
	}
	if calls != 2 || result.CoverHeadline != "草原奶白" {
		t.Fatalf("calls = %d, result = %+v", calls, result)
	}
	if !strings.Contains(prompts[1], "上一次输出无法解析") {
		t.Fatalf("retry prompt did not carry the parse failure: %s", prompts[1])
	}
}

func TestClonePhotoCaptionSurfacesRepeatedFailure(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		calls++
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"不是 JSON"}}]}`))
	}))
	defer server.Close()

	_, err := generateClonePhotoCopy(context.Background(),
		ai.Provider{Protocol: "ark", BaseURL: server.URL, Model: "fixture"}, "xiaohongshu",
		map[string]interface{}{}, []ai.Reference{{Kind: "image", MIME: "image/jpeg", Data: []byte("page")}})
	if err == nil || calls != clonePhotoCopyAttempts {
		t.Fatalf("calls = %d, err = %v", calls, err)
	}
	if !strings.Contains(err.Error(), "连续 3 次") || !strings.Contains(err.Error(), "不是有效 JSON") {
		t.Fatalf("err = %v", err)
	}
}

func TestDirectCloneKeepsPrefixAndModelLimits(t *testing.T) {
	scenes := []cloneSceneInput{
		{Index: 1, Start: 0, End: 4, Production: "live_action", Description: "桌面开箱", Camera: "固定中景"},
		{Index: 2, Start: 4, End: 7, Production: "ai_video", Description: "展示面料", Camera: "侧面近景"},
		{Index: 3, Start: 7, End: 10, Production: "ai_video", Description: "长镜头收尾"},
	}
	allLive := planDirectCloneMotion(scenes, 4, 10)
	if allLive.Route != "reshoot" {
		t.Fatalf("only live-action footage should follow the reshoot route: %+v", allLive)
	}
	mixed := planDirectCloneMotion(scenes, 6, 10)
	if mixed.Route != "mixed" || mixed.End != 6 {
		t.Fatalf("motion plan must use the same bounded source prefix: %+v", mixed)
	}
	prompt := composeDirectClonePrompt(scenes, map[string]interface{}{"productName": "冲锋衣"}, mixed, 6, 2)
	if !strings.Contains(prompt, "@视频1") || !strings.Contains(prompt, "@图片2") ||
		!strings.Contains(prompt, "4.00–6.00秒") || strings.Contains(prompt, "长镜头收尾") {
		t.Fatalf("video prompt altered reference roles or the selected prefix: %s", prompt)
	}
	if directCloneDuration("doubao-seedance-2-5") != 30 || directCloneDuration("doubao-seedance-2-0-fast") != 15 {
		t.Fatal("seedance direct model limits do not match")
	}
}
