package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"strings"

	_ "image/jpeg"

	"github.com/gin-gonic/gin"
)

const studioMaskMaxBytes = 4 << 20

func decodeStudioMask(raw string) ([]byte, error) {
	_, encoded, found := strings.Cut(strings.TrimSpace(raw), ",")
	if !found || !strings.HasPrefix(raw, "data:image/png;base64,") {
		return nil, errors.New("请重新完成涂抹，遮罩必须为 PNG 图片")
	}
	if len(encoded) > studioMaskMaxBytes*4/3+4 {
		return nil, errors.New("涂抹遮罩不能超过 4 MB")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(data) == 0 || len(data) > studioMaskMaxBytes {
		return nil, errors.New("涂抹遮罩数据无效或超过 4 MB")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" || config.Width < 1 || config.Height < 1 ||
		config.Width > 8192 || config.Height > 8192 || int64(config.Width)*int64(config.Height) > 32_000_000 {
		return nil, errors.New("涂抹遮罩尺寸无效")
	}
	return data, nil
}

func (s *Server) prepareStudioMask(ctx context.Context, ownerID uint, params map[string]interface{}, source image.Image) ([]byte, error) {
	raw := firstText(params["maskDataUrl"])
	if raw == "" {
		return nil, errors.New("请先在涂抹画布标记需要处理的区域")
	}
	data, err := decodeStudioMask(raw)
	if err != nil {
		return nil, err
	}
	mask, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("无法读取涂抹遮罩")
	}
	bounds := source.Bounds()
	if mask.Bounds().Dx() != bounds.Dx() || mask.Bounds().Dy() != bounds.Dy() {
		return nil, errors.New("涂抹遮罩与原图尺寸不一致，请重新涂抹")
	}
	normalized := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(normalized, normalized.Bounds(), image.NewUniform(color.RGBA{A: 255}), image.Point{}, draw.Src)
	hasSelection := false
	for offsetY := 0; offsetY < bounds.Dy(); offsetY++ {
		for offsetX := 0; offsetX < bounds.Dx(); offsetX++ {
			_, _, _, alpha := mask.At(mask.Bounds().Min.X+offsetX, mask.Bounds().Min.Y+offsetY).RGBA()
			if alpha > 0 {
				hasSelection = true
				normalized.SetRGBA(offsetX, offsetY, color.RGBA{})
			}
		}
	}
	if !hasSelection {
		return nil, errors.New("请先涂抹至少一个需要处理的区域")
	}
	var output bytes.Buffer
	if err := png.Encode(&output, normalized); err != nil {
		return nil, errors.New("无法保存涂抹遮罩")
	}
	key := newObjectKey(fmt.Sprintf("studio-masks/%d", ownerID), ".png")
	if err := s.putObject(ctx, key, bytes.NewReader(output.Bytes()), int64(output.Len()), "image/png"); err != nil {
		return nil, errors.New("涂抹遮罩保存失败")
	}
	params["maskObjectKey"] = key
	delete(params, "maskDataUrl")
	return output.Bytes(), nil
}

func studioMaskReference(ctx context.Context, openObject func(context.Context, string) (io.ReadCloser, error), params map[string]interface{}) ([]byte, error) {
	key := sanitizeObjectKey(firstText(params["maskObjectKey"]))
	if key == "" || key != firstText(params["maskObjectKey"]) {
		return nil, errors.New("涂抹遮罩已失效，请重新涂抹")
	}
	reader, err := openObject(ctx, key)
	if err != nil {
		return nil, errors.New("无法读取涂抹遮罩，请重新提交")
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, studioMaskMaxBytes+1))
	if err != nil || len(data) == 0 || len(data) > studioMaskMaxBytes {
		return nil, errors.New("涂抹遮罩不可用，请重新提交")
	}
	return data, nil
}

func validateStudioMaskRequest(c *gin.Context, req *studioJobReq) error {
	if req.Tool != "image_inpaint" && req.Tool != "image_erase" {
		if req.Params != nil {
			delete(req.Params, "maskDataUrl")
			delete(req.Params, "maskObjectKey")
		}
		return nil
	}
	if req.Params == nil {
		return errors.New("请先选择原图并完成涂抹")
	}
	delete(req.Params, "maskObjectKey")
	if _, err := decodeStudioMask(firstText(req.Params["maskDataUrl"])); err != nil {
		return err
	}
	return nil
}

func studioMaskOutputSize(width, height int) string {
	if width < 1 || height < 1 {
		return "1024x1024"
	}
	if width == height {
		return "1024x1024"
	}
	if height > width {
		return "1024x1536"
	}
	return "1536x1024"
}

func (s *Server) fitStudioMaskResult(ctx context.Context, objectKey string, width, height int) ([]byte, string, string, error) {
	if width < 1 || height < 1 || width > 8192 || height > 8192 || int64(width)*int64(height) > 32_000_000 {
		return nil, "", "", errors.New("原图尺寸无效，无法合成局部处理结果")
	}
	reader, err := s.openObject(ctx, objectKey)
	if err != nil {
		return nil, "", "", errors.New("局部处理结果读取失败")
	}
	data, err := io.ReadAll(io.LimitReader(reader, 32<<20+1))
	_ = reader.Close()
	if err != nil || len(data) == 0 || len(data) > 32<<20 {
		return nil, "", "", errors.New("局部处理结果不可用")
	}
	generated, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", "", errors.New("局部处理结果不是有效图片")
	}
	target := image.Rect(0, 0, width, height)
	canvas := image.NewRGBA(target)
	genWidth, genHeight := generated.Bounds().Dx(), generated.Bounds().Dy()
	if genWidth == width && genHeight == height {
		draw.Draw(canvas, target, generated, generated.Bounds().Min, draw.Src)
	} else {
		scale := math.Min(float64(width)/float64(genWidth), float64(height)/float64(genHeight))
		scaledWidth := int(math.Round(float64(genWidth) * scale))
		scaledHeight := int(math.Round(float64(genHeight) * scale))
		if scaledWidth < 1 {
			scaledWidth = 1
		}
		if scaledHeight < 1 {
			scaledHeight = 1
		}
		offsetX, offsetY := (width-scaledWidth)/2, (height-scaledHeight)/2
		for dstY := 0; dstY < scaledHeight; dstY++ {
			srcY := generated.Bounds().Min.Y + dstY*genHeight/scaledHeight
			for dstX := 0; dstX < scaledWidth; dstX++ {
				srcX := generated.Bounds().Min.X + dstX*genWidth/scaledWidth
				canvas.Set(offsetX+dstX, offsetY+dstY, generated.At(srcX, srcY))
			}
		}
	}
	var output bytes.Buffer
	if err := png.Encode(&output, canvas); err != nil {
		return nil, "", "", errors.New("局部处理结果合成失败")
	}
	return output.Bytes(), "image/png", ".png", nil
}
