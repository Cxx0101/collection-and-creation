package httpapi

import (
	"context"
	"testing"
)

func TestCloneDownloaderURLCanonicalizesDouyinShare(t *testing.T) {
	share := "https://www.iesdouyin.com/share/video/7547640709256400147/?region=US&mid=7547640622824311552&share_sign=abc"
	if got := cloneDownloaderURL(share); got != "https://www.douyin.com/video/7547640709256400147" {
		t.Fatalf("cloneDownloaderURL = %q", got)
	}
	canonical := "https://www.douyin.com/video/7547640709256400147"
	if got := cloneDownloaderURL(canonical); got != canonical {
		t.Fatalf("canonical url rewritten: %q", got)
	}
	note := "https://www.xiaohongshu.com/explore/6a75aaae000000002c0005e7?xsec_token=abc"
	if got := cloneDownloaderURL(note); got != note {
		t.Fatalf("xiaohongshu url rewritten: %q", got)
	}
}

func TestCloneDownloaderCandidatesPreferCanonicalThenShare(t *testing.T) {
	share := "https://www.iesdouyin.com/share/video/7547640709256400147/?region=US"
	got := cloneDownloaderCandidates(share)
	if len(got) != 3 {
		t.Fatalf("candidates = %#v", got)
	}
	if got[0] != "https://www.douyin.com/video/7547640709256400147" ||
		got[1] != "https://www.iesdouyin.com/share/video/7547640709256400147/" ||
		got[2] != share {
		t.Fatalf("candidates = %#v", got)
	}
}

func TestCloneVideoContentType(t *testing.T) {
	if !cloneVideoContentType("video/mp4") || !cloneVideoContentType("application/octet-stream") {
		t.Fatal("video and octet-stream must be accepted")
	}
	if cloneVideoContentType("text/html") || cloneVideoContentType("image/jpeg") || cloneVideoContentType("") {
		t.Fatal("non-video content types must be rejected")
	}
}

func TestBrowserUnsafeImageDetectsHeif(t *testing.T) {
	if !browserUnsafeImage("image/heif", ".jpg") {
		t.Fatal("image/heif must be treated as browser-unsafe")
	}
	if !browserUnsafeImage("application/octet-stream", ".heic") {
		t.Fatal(".heic must be treated as browser-unsafe")
	}
	if browserUnsafeImage("image/jpeg", ".jpg") || browserUnsafeImage("image/webp", ".webp") {
		t.Fatal("jpeg and webp are browser-safe")
	}
}

func TestNormalizeStoredImageKeepsBrowserSafeBytes(t *testing.T) {
	data := []byte("not-an-image")
	out, ext := normalizeStoredImage(context.Background(), data, "image/png", ".png")
	if string(out) != string(data) || ext != ".png" {
		t.Fatalf("browser-safe image was rewritten: ext=%s", ext)
	}
}

func TestCollectionImageURLsExtractsXiaohongshuImages(t *testing.T) {
	raw := `{"noteInfo":{"noteImages":[
		{"imageUrl":"https://ci.xiaohongshu.com/notes_pre_post/one.jpg"},
		{"imageUrl":"https://ci.xiaohongshu.com/notes_pre_post/two.jpg"}
	],"user":{"avatar":"https://ci.xiaohongshu.com/avatar.jpg"}}}`
	urls := collectionImageURLs(raw, "")
	if len(urls) != 2 {
		t.Fatalf("expected 2 image urls, got %d: %+v", len(urls), urls)
	}
	if urls[0] != "https://ci.xiaohongshu.com/notes_pre_post/one.jpg" {
		t.Fatalf("unexpected order: %+v", urls)
	}
}

func TestCollectionImageURLsFallsBackToCover(t *testing.T) {
	urls := collectionImageURLs("", "https://example.com/cover.jpg")
	if len(urls) != 1 || urls[0] != "https://example.com/cover.jpg" {
		t.Fatalf("expected cover fallback, got %+v", urls)
	}
}

func TestCollectionImageURLsKeepsContentImagesBeforeCover(t *testing.T) {
	raw := `{
		"cover":{"url":"https://sns-img.example.com/cover.jpg"},
		"images":[
			{"url":"https://sns-img.example.com/one.jpg"},
			{"url":"https://sns-img.example.com/two.jpg"}
		]
	}`
	urls := collectionImageURLs(raw, "")
	if len(urls) != 3 {
		t.Fatalf("expected three image urls, got %d: %+v", len(urls), urls)
	}
	if urls[0] != "https://sns-img.example.com/one.jpg" || urls[1] != "https://sns-img.example.com/two.jpg" {
		t.Fatalf("content image order changed: %+v", urls)
	}
	if urls[2] != "https://sns-img.example.com/cover.jpg" {
		t.Fatalf("cover should follow content images: %+v", urls)
	}
}

func TestCollectionImageURLsUsesOneResolutionPerPage(t *testing.T) {
	raw := `{"provider_data":{"aweme_info":{"images":[
		{"url_list":["https://static.douyinpic.com/front.jpg","https://static.douyinpic.com/front-small.jpg"]},
		{"url_list":["https://static.douyinpic.com/detail.jpg"]}
	]}}}`
	urls := collectionImageURLs(raw, "")
	if len(urls) != 2 || urls[0] != "https://static.douyinpic.com/front.jpg" || urls[1] != "https://static.douyinpic.com/detail.jpg" {
		t.Fatalf("different encodings must not count as different post pages: %+v", urls)
	}
}
