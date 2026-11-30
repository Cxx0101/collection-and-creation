package tikhub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDouyinVideoID(t *testing.T) {
	cases := map[string]string{
		"https://www.iesdouyin.com/share/video/7547640709256400147/?region=US&mid=1": "7547640709256400147",
		"https://www.douyin.com/video/7547640709256400147":                           "7547640709256400147",
		"https://www.douyin.com/note/7547640709256400147":                            "7547640709256400147",
		"https://www.xiaohongshu.com/explore/6a75aaae000000002c0005e7":               "",
	}
	for input, want := range cases {
		if got := DouyinVideoID(input); got != want {
			t.Fatalf("DouyinVideoID(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestDouyinVideoRefreshesPlaybackURL(t *testing.T) {
	var gotID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/douyin/web/fetch_one_video" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		gotID = r.URL.Query().Get("aweme_id")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 200,
			"data": map[string]interface{}{
				"aweme_detail": map[string]interface{}{
					"aweme_id": "7547640709256400147",
					"desc":     "青果绿冲锋衣和户外绝配",
					"statistics": map[string]interface{}{
						"digg_count": float64(1200), "comment_count": float64(30),
					},
					"video": map[string]interface{}{
						"duration": float64(15000),
						"play_addr": map[string]interface{}{
							"url_list": []interface{}{"https://v3-search.douyinvod.com/fresh/video.mp4"},
						},
					},
				},
			},
		})
	}))
	defer server.Close()
	client, err := New(Config{BaseURL: server.URL, APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	item, err := client.DouyinVideo(context.Background(), "", "https://www.iesdouyin.com/share/video/7547640709256400147/?region=US")
	if err != nil {
		t.Fatal(err)
	}
	if gotID != "7547640709256400147" {
		t.Fatalf("aweme_id = %q", gotID)
	}
	if item.MediaURL != "https://v3-search.douyinvod.com/fresh/video.mp4" || item.ContentType != "video" {
		t.Fatalf("item = %#v", item)
	}
	if item.URL != "https://www.douyin.com/video/7547640709256400147" {
		t.Fatalf("canonical url = %q", item.URL)
	}
}

func TestDouyinVideoRejectsImagePost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 200,
			"data": map[string]interface{}{
				"aweme_detail": map[string]interface{}{
					"aweme_id":   "7547640709256400147",
					"desc":       "图文作品",
					"statistics": map[string]interface{}{"digg_count": float64(10)},
					"images": []interface{}{
						map[string]interface{}{"url_list": []interface{}{"https://cdn.example.com/a.jpg"}},
					},
				},
			},
		})
	}))
	defer server.Close()
	client, err := New(Config{BaseURL: server.URL, APIKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.DouyinVideo(context.Background(), "7547640709256400147", ""); err == nil {
		t.Fatal("image post must be rejected for video clone")
	}
}
