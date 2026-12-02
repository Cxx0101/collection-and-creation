package tikhub

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var xiaohongshuNoteID = regexp.MustCompile(`(?i)(?:explore|discovery/item|item)/([0-9a-f]{24})`)

func XiaohongshuNoteID(shareText string) string {
	if match := xiaohongshuNoteID.FindStringSubmatch(shareText); len(match) == 2 {
		return strings.ToLower(match[1])
	}
	return ""
}

func (c *Client) XiaohongshuNote(ctx context.Context, noteID, shareText string) (Item, error) {
	noteID = strings.TrimSpace(noteID)
	shareText = strings.TrimSpace(shareText)
	if noteID == "" {
		noteID = XiaohongshuNoteID(shareText)
	}
	if noteID == "" && shareText == "" {
		return Item{}, errors.New("请提供小红书笔记链接")
	}
	query := url.Values{}
	if noteID != "" {
		query.Set("note_id", noteID)
	} else {
		query.Set("share_text", shareText)
	}
	data, err := c.fetch(ctx, http.MethodGet, "/api/v1/xiaohongshu/app_v2/get_image_note_detail", query, nil)
	if err != nil {
		return Item{}, err
	}
	if success, ok := data["success"].(bool); ok && !success {
		return Item{}, errors.New("小红书笔记详情通道返回失败，请稍后重试")
	}
	if code := numberValue(data["code"]); data["code"] != nil && code != 0 && code != 200 {
		return Item{}, errors.New(firstNonEmpty(stringValue(data["msg"]), stringValue(data["message"]), "小红书笔记详情不可用"))
	}
	card := findMapByKey(data, "note_card")
	if card == nil {
		card = findMapByKey(data, "note")
	}
	if card == nil {
		return Item{}, errors.New("小红书未返回笔记内容，请确认链接有效")
	}
	if noteID == "" {
		noteID = firstString(card, "note_id", "id")
	}
	if noteID == "" {
		return Item{}, errors.New("小红书未返回笔记内容，请确认链接有效")
	}
	wrapped := map[string]interface{}{"note_id": noteID, "note_card": card}
	if token := firstString(data, "xsec_token"); token != "" {
		wrapped["xsec_token"] = token
	}
	item, ok := normalizeXiaohongshu(wrapped, c.heatWeights)
	if !ok {
		return Item{}, errors.New("小红书笔记缺少标题或正文，无法作为复刻原帖")
	}
	if item.ExternalID == "" {
		item.ExternalID = noteID
	}
	return item, nil
}
