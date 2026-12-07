package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"sparkstudio/backend/internal/models"
)

func TestUserProviderModelsKeepPerModelCapabilities(t *testing.T) {
	var provider models.UserProviderConfig
	request := userProviderReq{ModelConfigs: []models.UserProviderModel{
		{ModelID: "qa-image", DisplayName: "Image", Capability: "image"},
		{ModelID: "qa-video", DisplayName: "Video", Capability: "video"},
		{ModelID: "qa-text", Capability: "understanding"},
	}}
	if err := saveUserProviderModels(request, &provider); err != nil {
		t.Fatal(err)
	}
	configured := userProviderModels(provider)
	if len(configured) != 3 || configured[1].Capability != "video" || configured[2].DisplayName != "qa-text" {
		t.Fatalf("unexpected configured models: %+v", configured)
	}
	if provider.Models != "qa-image,qa-video,qa-text" {
		t.Fatalf("legacy model list was not synchronized: %q", provider.Models)
	}
	request.ModelConfigs[0].Capability = "understanding"
	if err := saveUserProviderModels(request, &provider); err != nil {
		t.Fatal(err)
	}
	if userProviderModels(provider)[0].Capability != "understanding" {
		t.Fatal("model capability update was ignored")
	}
}

func TestLegacyUserProviderUsesSharedCapability(t *testing.T) {
	provider := models.UserProviderConfig{Models: "old-image, old-video", Capability: "image"}
	configured := userProviderModels(provider)
	if len(configured) != 2 || configured[0].Capability != "image" || configured[1].Capability != "image" {
		t.Fatalf("legacy configuration changed: %+v", configured)
	}
}

func TestUserProviderModelsRejectDuplicateOrInvalidCapabilities(t *testing.T) {
	for _, configured := range [][]models.UserProviderModel{
		{},
		{{ModelID: "same", Capability: "image"}, {ModelID: "same", Capability: "video"}},
		{{ModelID: "image,model", Capability: "image"}},
		{{ModelID: "invalid-capability", Capability: "unknown"}},
	} {
		var provider models.UserProviderConfig
		if err := saveUserProviderModels(userProviderReq{ModelConfigs: configured}, &provider); err == nil {
			t.Fatalf("invalid configuration was accepted: %+v", configured)
		}
	}
}

func TestUserProviderPayloadDoesNotExposeSecrets(t *testing.T) {
	provider := models.UserProviderConfig{APIKey: "api-private", SecretKey: "secret-private"}
	encoded, err := json.Marshal(provider)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(encoded) || strings.Contains(string(encoded), "api-private") || strings.Contains(string(encoded), "secret-private") {
		t.Fatalf("provider secrets exposed: %s", encoded)
	}
}
