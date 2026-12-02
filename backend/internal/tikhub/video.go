package tikhub

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var douyinVideoIDPattern = regexp.MustCompile(`(?:video|note|share/video|share/note)/([0-9]{6,})`)

func DouyinVideoID(shareText string) string {
	if match := douyinVideoIDPattern.FindStringSubmatch(shareText); len(match) == 2 {
		return match[1]
	}
	return ""
}

func (c *Client) DouyinVideo(ctx context.Context, awemeID, shareURL string) (Item, error) {
	awemeID = strings.TrimSpace(awemeID)
	shareURL = strings.TrimSpace(shareURL)
	if awemeID == "" {
		awemeID = DouyinVideoID(shareURL)
	}
	if awemeID == "" && shareURL == "" {
		return Item{}, errors.New("请提供抖音作品链接")
	}
	var data map[string]interface{}
	var err error
	if awemeID != "" {
		query := url.Values{}
		query.Set("aweme_id", awemeID)
		data, err = c.fetch(ctx, http.MethodGet, "/api/v1/douyin/web/fetch_one_video", query, nil)
	} else {
		query := url.Values{}
		query.Set("share_url", shareURL)
		data, err = c.fetch(ctx, http.MethodGet, "/api/v1/douyin/web/fetch_one_video_by_share_url", query, nil)
	}
	if err != nil {
		return Item{}, err
	}
	detail := findMapByKey(data, "aweme_detail")
	if detail == nil {
		detail = findMapByKey(data, "aweme_info")
	}
	if detail == nil {
		if _, ok := data["aweme_id"]; ok {
			detail = data
		}
	}
	if detail == nil {
		return Item{}, errors.New("抖音未返回作品内容，请确认链接有效")
	}
	item, ok := normalizeDouyin(detail, c.heatWeights)
	if !ok {
		return Item{}, errors.New("抖音作品缺少标题或互动数据，无法作为复刻原帖")
	}
	if item.ContentType != "video" || item.MediaURL == "" {
		return Item{}, errors.New("这条抖音作品不是可下载的视频，请改用图文复刻")
	}
	if item.ExternalID == "" {
		item.ExternalID = awemeID
	}
	return item, nil
}
