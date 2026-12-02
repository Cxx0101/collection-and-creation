package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func maskTestPNG(t *testing.T, width, height int, painted bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if painted {
		for y := 0; y < height/2; y++ {
			for x := 0; x < width/2; x++ {
				img.SetRGBA(x, y, color.RGBA{R: 176, G: 23, B: 90, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func maskDataURL(data []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}

func TestDecodeStudioMaskRejectsInvalidInput(t *testing.T) {
	if _, err := decodeStudioMask("not-a-data-url"); err == nil {
		t.Fatal("accepted a non data URL")
	}
	if _, err := decodeStudioMask("data:image/jpeg;base64," + base64.StdEncoding.EncodeToString([]byte("x"))); err == nil {
		t.Fatal("accepted a non PNG mask")
	}
	if _, err := decodeStudioMask(maskDataURL(maskTestPNG(t, 9000, 10, false))); err == nil {
		t.Fatal("accepted an oversized mask")
	}
	if _, err := decodeStudioMask(maskDataURL(maskTestPNG(t, 64, 48, true))); err != nil {
		t.Fatalf("valid mask rejected: %v", err)
	}
}

func TestPrepareStudioMaskPersistsOpenAIStyleMask(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db, UploadDir: t.TempDir(), PublicURL: "http://127.0.0.1:9"}
	source := image.NewRGBA(image.Rect(0, 0, 64, 48))
	params := map[string]interface{}{"maskDataUrl": maskDataURL(maskTestPNG(t, 64, 48, true))}
	if _, err := server.prepareStudioMask(context.Background(), 7, params, source); err != nil {
		t.Fatal(err)
	}
	if _, exists := params["maskDataUrl"]; exists {
		t.Fatal("maskDataUrl should be removed from persisted params")
	}
	key, _ := params["maskObjectKey"].(string)
	if !strings.HasPrefix(key, "studio-masks/7/") {
		t.Fatalf("mask key = %q", key)
	}
	data, err := studioMaskReference(context.Background(), server.openObject, params)
	if err != nil {
		t.Fatal(err)
	}
	mask, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, alpha := mask.At(1, 1).RGBA(); alpha != 0 {
		t.Fatal("painted area should be transparent in the OpenAI mask")
	}
	if _, _, _, alpha := mask.At(60, 40).RGBA(); alpha != 0xFFFF {
		t.Fatal("unpainted area should stay opaque in the OpenAI mask")
	}
}

func TestPrepareStudioMaskValidatesSelectionAndSize(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db, UploadDir: t.TempDir(), PublicURL: "http://127.0.0.1:9"}
	source := image.NewRGBA(image.Rect(0, 0, 64, 48))
	empty := map[string]interface{}{"maskDataUrl": maskDataURL(maskTestPNG(t, 64, 48, false))}
	if _, err := server.prepareStudioMask(context.Background(), 7, empty, source); err == nil {
		t.Fatal("accepted a mask without any painted area")
	}
	mismatched := map[string]interface{}{"maskDataUrl": maskDataURL(maskTestPNG(t, 32, 24, true))}
	if _, err := server.prepareStudioMask(context.Background(), 7, mismatched, source); err == nil {
		t.Fatal("accepted a mask that does not match the source size")
	}
}

func TestFitStudioMaskResultCompositesBackToSourceCanvas(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db, UploadDir: t.TempDir(), PublicURL: "http://127.0.0.1:9"}
	generated := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			generated.SetRGBA(x, y, color.RGBA{R: 200, G: 30, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, generated); err != nil {
		t.Fatal(err)
	}
	key := "generated/test/fit.png"
	if err := server.putObject(context.Background(), key, bytes.NewReader(buf.Bytes()), int64(buf.Len()), "image/png"); err != nil {
		t.Fatal(err)
	}
	data, mimeType, ext, err := server.fitStudioMaskResult(context.Background(), key, 64, 48)
	if err != nil {
		t.Fatal(err)
	}
	if mimeType != "image/png" || ext != ".png" {
		t.Fatalf("mime/ext = %s %s", mimeType, ext)
	}
	fitted, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if fitted.Bounds().Dx() != 64 || fitted.Bounds().Dy() != 48 {
		t.Fatalf("fitted bounds = %v", fitted.Bounds())
	}
	if _, _, _, alpha := fitted.At(60, 24).RGBA(); alpha != 0 {
		t.Fatal("letterbox area should stay transparent")
	}
	if r, _, _, alpha := fitted.At(32, 24).RGBA(); alpha != 0xFFFF || r < 0x8000 {
		t.Fatal("center should contain the generated content")
	}
}
