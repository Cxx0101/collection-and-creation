package tikhub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestXiaohongshuNoteIDReadsShareLinks(t *testing.T) {
	cases := map[string]string{
		"https://www.xiaohongshu.com/explore/69bfbb540000000023016d95?xsec_token=abc": "69bfbb540000000023016d95",
		"58 今天我也是勇了 http://xhslink.com/a/xyz，复制本条信息":                                  "",
		"https://www.xiaohongshu.com/discovery/item/6aeaff460000000015020cd0":         "6aeaff460000000015020cd0",
	}
	for input, want := range cases {
		if got := XiaohongshuNoteID(input); got != want {
			t.Fatalf("XiaohongshuNoteID(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestXiaohongshuNoteReturnsImagesAndCopy(t *testing.T) {
	var requestPath string
	var query url.Values
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requestPath = request.URL.Path
		query = request.URL.Query()
		response.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(response).Encode(map[string]interface{}{
			"code": 200,
			"data": map[string]interface{}{
				"success": true,
				"code":    0,
				"data": map[string]interface{}{
					"note_card": map[string]interface{}{
						"note_id":       "69bfbb540000000023016d95",
						"display_title": "今天我也是勇了，穿冲锋衣来川西",
						"desc":          "今天的川西太美啦",
						"type":          "normal",
						"user":          map[string]interface{}{"nickname": "小乔的OOTD"},
						"image_list": []interface{}{
							map[string]interface{}{"url_default": "https://sns-webpic.xhscdn.com/one.jpg"},
							map[string]interface{}{"url_default": "https://sns-webpic.xhscdn.com/two.jpg"},
						},
					},
				},
			},
		})
	}))
	defer server.Close()

	client, err := New(Config{BaseURL: server.URL, APIKey: "token"})
	if err != nil {
		t.Fatal(err)
	}
	note, err := client.XiaohongshuNote(context.Background(), "69bfbb540000000023016d95", "")
	if err != nil {
		t.Fatalf("XiaohongshuNote: %v", err)
	}
	if requestPath != "/api/v1/xiaohongshu/app_v2/get_image_note_detail" ||
		query.Get("note_id") != "69bfbb540000000023016d95" {
		t.Fatalf("request = %s %#v", requestPath, query)
	}
	if note.Title != "今天我也是勇了，穿冲锋衣来川西" || note.Description != "今天的川西太美啦" ||
		note.ContentType != "image" || note.ExternalID != "69bfbb540000000023016d95" {
		t.Fatalf("note = %#v", note)
	}
	raw, _ := json.Marshal(note.Raw)
	if !json.Valid(raw) || len(raw) == 0 {
		t.Fatalf("raw payload missing: %s", raw)
	}
}

func TestXiaohongshuNoteRejectsUpstreamFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(response).Encode(map[string]interface{}{
			"code": 200,
			"data": map[string]interface{}{"success": false, "code": 500, "msg": "服务异常"},
		})
	}))
	defer server.Close()

	client, err := New(Config{BaseURL: server.URL, APIKey: "token"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.XiaohongshuNote(context.Background(), "69bfbb540000000023016d95", ""); err == nil {
		t.Fatal("expected upstream failure to surface as an error")
	}
}
