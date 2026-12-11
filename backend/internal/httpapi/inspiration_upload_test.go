package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"sparkstudio/backend/internal/models"
)

func TestInspirationAgreementVersionFollowsContent(t *testing.T) {
	first := inspirationAgreementVersion("灵感作品上传协议", "第一版协议")
	if first == "" || first != inspirationAgreementVersion("灵感作品上传协议", "第一版协议") {
		t.Fatal("agreement version must be stable for identical content")
	}
	if first == inspirationAgreementVersion("灵感作品上传协议", "第二版协议") {
		t.Fatal("agreement version must change when the content changes")
	}
	if len(first) != 16 {
		t.Fatalf("unexpected agreement version length: %q", first)
	}
}

func TestInspirationReviewStatus(t *testing.T) {
	now := time.Now()
	submitter := uint(9)
	for _, test := range []struct {
		name string
		row  models.Inspiration
		want string
	}{
		{"published", models.Inspiration{PublishedAt: &now, ReviewStatus: "pending"}, "approved"},
		{"pending", models.Inspiration{SubmitterID: &submitter, ReviewStatus: "pending"}, "pending"},
		{"rejected", models.Inspiration{SubmitterID: &submitter, ReviewStatus: "rejected"}, "rejected"},
		{"legacy submission", models.Inspiration{SubmitterID: &submitter}, "pending"},
		{"admin draft", models.Inspiration{}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := inspirationReviewStatus(test.row); got != test.want {
				t.Fatalf("status = %q, want %q", got, test.want)
			}
		})
	}
}

func TestInspirationUploadSettingsValidation(t *testing.T) {
	for _, key := range []string{"inspiration.upload.enabled", "inspiration.upload.title", "inspiration.upload.content", "inspiration.categories"} {
		if !editableSettings[key] {
			t.Fatalf("setting %s must be editable from the admin console", key)
		}
	}
	if _, _, err := normalizeEditableSetting(nil, "inspiration.upload.enabled", "true"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := normalizeEditableSetting(nil, "inspiration.upload.title", "投稿协议"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := normalizeEditableSetting(nil, "inspiration.upload.content", "协议正文"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := normalizeEditableSetting(nil, "inspiration.upload.content", "   "); err == nil {
		t.Fatal("empty agreement content must be rejected")
	}
	if _, _, err := normalizeEditableSetting(nil, "inspiration.upload.content", strings.Repeat("字", inspirationUploadContentMax+1)); err == nil {
		t.Fatal("oversized agreement content must be rejected")
	}
	text, _, err := normalizeEditableSetting(nil, "inspiration.categories", `[" 户外服饰 ","户外服饰","","IP"]`)
	if err != nil {
		t.Fatal(err)
	}
	if text != `["户外服饰","IP"]` {
		t.Fatalf("normalized categories = %s", text)
	}
	if _, _, err := normalizeEditableSetting(nil, "inspiration.categories", `"户外服饰"`); err == nil {
		t.Fatal("categories must be a JSON array")
	}
	if _, _, err := normalizeEditableSetting(nil, "inspiration.categories", `["`+strings.Repeat("字", 49)+`"]`); err == nil {
		t.Fatal("oversized category name must be rejected")
	}
}

func TestInspirationUploadRoutesRegister(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	(&Server{}).RegisterRoutes(router)
}

func TestPublicSubmitterNameMasksPhone(t *testing.T) {
	if got := publicSubmitterName("13812345678"); got != "138****5678" {
		t.Fatalf("phone fallback must be masked, got %q", got)
	}
	if got := publicSubmitterName(" 创作者小明 "); got != "创作者小明" {
		t.Fatalf("nickname must be trimmed and kept, got %q", got)
	}
}
