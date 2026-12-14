package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGenerateImageSendsMaskToOpenAIEdits(t *testing.T) {
	maskBytes := []byte("mask-png-bytes")
	var gotPath string
	var maskSeen, imageSeen bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || !strings.HasPrefix(mediaType, "multipart/") {
			t.Errorf("content type = %s", r.Header.Get("Content-Type"))
		}
		reader := multipart.NewReader(r.Body, params["boundary"])
		for {
			part, err := reader.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "mask":
				maskSeen = string(data) == string(maskBytes) && part.FileName() == "mask.png"
			case "image[]":
				imageSeen = string(data) == "source-image"
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString([]byte("output")) + `"}]}`))
	}))
	defer server.Close()

	result, err := generateOpenAIImage(context.Background(), Provider{
		Protocol: "openai", BaseURL: server.URL, APIKey: "mock-image-key", Model: "gpt-image-1",
	}, ImageRequest{
		Prompt: "只修改涂抹区域", Size: "1024x1536",
		References: []Reference{{Kind: "image", MIME: "image/png", Data: []byte("source-image")}},
		Mask:       maskBytes,
	})
	if err != nil {
		t.Fatalf("generateOpenAIImage: %v", err)
	}
	if gotPath != "/images/edits" {
		t.Fatalf("path = %s", gotPath)
	}
	if !maskSeen || !imageSeen {
		t.Fatalf("mask sent = %v, image sent = %v", maskSeen, imageSeen)
	}
	if string(result.Data) != "output" {
		t.Fatalf("result = %q", result.Data)
	}
}

func TestGenerateImageRejectsMaskOnUnsupportedProtocol(t *testing.T) {
	for _, protocol := range []string{"ark", "volcengine", "google"} {
		_, err := GenerateImage(context.Background(), Provider{Protocol: protocol}, ImageRequest{Mask: []byte("mask")})
		if err == nil {
			t.Fatalf("%s accepted a mask edit", protocol)
		}
	}
	if !ProtocolSupportsMask("openai") || !ProtocolSupportsMask("custom") {
		t.Fatal("openai-compatible protocols should support masks")
	}
}

func TestSubmitArkVideoUsesURLForVideoReferences(t *testing.T) {
	var payload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"task-1"}`))
	}))
	defer server.Close()

	_, err := submitArkVideo(context.Background(), Provider{
		Protocol: "ark",
		BaseURL:  server.URL,
		APIKey:   "test-key",
		Model:    "doubao-seedance-2-0-fast",
	}, VideoRequest{
		Prompt: "参考视频主体动作生成新视频",
		References: []Reference{
			{Kind: "video", MIME: "video/mp4", URL: "https://cdn.example.com/reference.mp4"},
			{
				Kind: "image", Role: "first_frame", MIME: "image/png", Data: []byte("image"),
				URL: "https://cdn.example.com/reference.png",
			},
		},
	})
	if err != nil {
		t.Fatalf("submitArkVideo: %v", err)
	}

	content, ok := payload["content"].([]interface{})
	if !ok || len(content) != 3 {
		t.Fatalf("content = %#v", payload["content"])
	}
	video, _ := content[1].(map[string]interface{})
	if video["type"] != "video_url" || video["role"] != "reference_video" {
		t.Fatalf("video reference = %#v", video)
	}
	videoURL, _ := video["video_url"].(map[string]interface{})
	if videoURL["url"] != "https://cdn.example.com/reference.mp4" {
		t.Fatalf("video url = %#v", videoURL["url"])
	}
	image, _ := content[2].(map[string]interface{})
	if image["type"] != "image_url" || image["role"] != "first_frame" {
		t.Fatalf("image reference = %#v", image)
	}
	imageURL, _ := image["image_url"].(map[string]interface{})
	if imageURL["url"] != "https://cdn.example.com/reference.png" {
		t.Fatalf("image url = %#v", imageURL["url"])
	}
}

func TestGenerateTextRequestsJSONModeAndTokenBudget(t *testing.T) {
	var payload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"caption\":\"ok\"}"}}]}`))
	}))
	defer server.Close()

	text, err := GenerateTextWithOptions(context.Background(), Provider{
		Protocol: "ark", BaseURL: server.URL, APIKey: "token", Model: "doubao-seed-2-1-pro",
	}, "system", "prompt", nil, TextOptions{JSONOnly: true, MaxTokens: 8192})
	if err != nil {
		t.Fatalf("GenerateTextWithOptions: %v", err)
	}
	if text != `{"caption":"ok"}` {
		t.Fatalf("text = %q", text)
	}
	format, _ := payload["response_format"].(map[string]interface{})
	if format["type"] != "json_object" || payload["max_tokens"] != float64(8192) {
		t.Fatalf("payload = %#v", payload)
	}
}

func TestGenerateTextDisablesArkThinking(t *testing.T) {
	var payload map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	if _, err := GenerateTextWithOptions(context.Background(), Provider{
		Protocol: "ark", BaseURL: server.URL, APIKey: "token", Model: "doubao-seed-2-1-pro",
	}, "system", "prompt", nil, TextOptions{DisableThinking: true}); err != nil {
		t.Fatalf("GenerateTextWithOptions: %v", err)
	}
	thinking, _ := payload["thinking"].(map[string]interface{})
	if thinking["type"] != "disabled" {
		t.Fatalf("thinking = %#v", payload["thinking"])
	}
}

func TestGenerateTextRetriesWithoutUnsupportedThinking(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if _, ok := payload["thinking"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"thinking is not supported"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	text, err := GenerateTextWithOptions(context.Background(), Provider{
		Protocol: "ark", BaseURL: server.URL, APIKey: "token", Model: "doubao-seed-2-1-pro",
	}, "system", "prompt", nil, TextOptions{DisableThinking: true})
	if err != nil || text != "ok" || calls != 2 {
		t.Fatalf("text = %q, calls = %d, err = %v", text, calls, err)
	}
}

func TestGenerateTextReportsTruncatedOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"{\"caption\":\"半"}}]}`))
	}))
	defer server.Close()

	_, err := GenerateText(context.Background(), Provider{
		Protocol: "ark", BaseURL: server.URL, APIKey: "token", Model: "m",
	}, "system", "prompt", nil)
	if err == nil || !strings.Contains(err.Error(), "截断") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateTextReportsReasoningOnlyResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"","reasoning_content":"思考中"}}]}`))
	}))
	defer server.Close()

	_, err := GenerateText(context.Background(), Provider{
		Protocol: "ark", BaseURL: server.URL, APIKey: "token", Model: "m",
	}, "system", "prompt", nil)
	if err == nil || !strings.Contains(err.Error(), "思考过程") {
		t.Fatalf("err = %v", err)
	}
}
