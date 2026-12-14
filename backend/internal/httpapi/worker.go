package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sparkstudio/backend/internal/egress"
	"sparkstudio/backend/internal/models"
	"sparkstudio/backend/internal/tikhub"
)

func workerSlotCount(envKey string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return fallback
	}
	if n > 16 {
		return 16
	}
	return n
}

var (
	studioSlots     = make(chan struct{}, workerSlotCount("STUDIO_WORKER_CONCURRENCY", 2))
	collectionSlots = make(chan struct{}, workerSlotCount("COLLECTION_WORKER_CONCURRENCY", 3))
)

func (s *Server) StartWorkers(ctx context.Context) (func(context.Context) error, error) {
	if err := s.recoverCollectionJobs(); err != nil {
		return nil, err
	}
	if err := s.recoverStudioJobs(); err != nil {
		return nil, err
	}
	for _, loop := range []func(context.Context){s.collectionWorkerLoop, s.studioWorkerLoop, s.workflowSchedulerLoop} {
		s.workers.Add(1)
		go func(loop func(context.Context)) {
			defer s.workers.Done()
			loop(ctx)
		}(loop)
	}
	return func(waitCtx context.Context) error {
		done := make(chan struct{})
		go func() { s.workers.Wait(); close(done) }()
		select {
		case <-done:
			return nil
		case <-waitCtx.Done():
			return waitCtx.Err()
		}
	}, nil
}

func (s *Server) recoverCollectionJobs() error {
	var ids []uint
	if err := s.DB.Model(&models.CollectionBatch{}).Where("status = ?", "running").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.failCollection(id, "服务重启中断了采集任务，已退回本步骤冻结积分，请重新发起"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) recoverStudioJobs() error {
	var jobs []models.StudioJob
	if err := s.DB.Where("status = ?", "running").Find(&jobs).Error; err != nil {
		return err
	}
	for _, job := range jobs {
		params := map[string]interface{}{}
		if job.Tool != "clone_photo" || !job.CreditsSettled ||
			json.Unmarshal([]byte(job.ParamsJSON), &params) != nil || !boolAsBool(params["captionRetryPending"]) {
			if err := s.failStudioJob(job.ID, "服务重启中断了任务，已退回预冻结积分，请重新发起"); err != nil {
				return err
			}
			continue
		}
		delete(params, "captionRetryPending")
		params["stage"] = "completed"
		params["photoCaptionError"] = "服务重启中断了文案重写，已保留成图，可重新生成文案"
		encoded, _ := json.Marshal(params)
		now := time.Now()
		if err := s.DB.Model(&models.StudioJob{}).Where("id = ? AND status = ?", job.ID, "running").Updates(map[string]interface{}{
			"status": "succeeded", "params_json": string(encoded), "completed_at": &now,
			"error_message": "",
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) collectionWorkerLoop(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.claimCollectionJobs(ctx)
		}
	}
}

func (s *Server) claimCollectionJobs(ctx context.Context) {
	var batches []models.CollectionBatch
	s.DB.WithContext(ctx).Where("status = ?", "queued").Order("id asc").Limit(cap(collectionSlots)).Find(&batches)
	for _, batch := range batches {
		select {
		case <-ctx.Done():
			return
		case collectionSlots <- struct{}{}:
		default:
			return
		}
		res := s.DB.WithContext(ctx).Model(&models.CollectionBatch{}).
			Where("id = ? AND status = ?", batch.ID, "queued").
			Update("status", "running")
		if res.Error != nil || res.RowsAffected == 0 {
			<-collectionSlots
			continue
		}
		batchID := batch.ID
		s.workers.Add(1)
		go func() {
			defer s.workers.Done()
			defer func() {
				if reason := recover(); reason != nil {
					s.failCollection(batchID, fmt.Sprintf("采集任务异常终止：%v", reason))
				}
				<-collectionSlots
			}()
			runCtx, cancel := context.WithTimeout(ctx, 12*time.Minute)
			s.registerCollectionCancel(batchID, cancel)
			defer func() {
				s.unregisterCollectionCancel(batchID)
				cancel()
			}()
			s.processCollectionBatch(runCtx, batchID)
		}()
	}
}

func (s *Server) processCollectionBatch(ctx context.Context, batchID uint) {
	var batch models.CollectionBatch
	if err := s.DB.First(&batch, batchID).Error; err != nil {
		return
	}
	var tk models.TikhubConfig
	s.DB.First(&tk)
	if !tk.Enabled {
		if !appIsDev() || batch.Mode == "workflow" {
			s.failCollection(batchID, "后台尚未启用 TikHub 采集通道")
			return
		}
		time.Sleep(500 * time.Millisecond)
		req := createBatchReq{
			Platform: batch.Platform, Keyword: batch.Keyword, Pages: batch.Pages,
			Limit: batch.Limit, ContentType: batch.ContentType, Days: batch.PublishedDays,
		}
		items := buildCollectionItems(batch.OwnerUserID, batch.ID, req)
		pages := batch.Pages
		if pages < 1 {
			pages = 1
		}
		nowMode := "demo"
		if err := s.finishCollection(batchID, items, pages, nowMode, ""); err != nil {
			s.failCollection(batchID, "示例采集落库失败："+err.Error())
		}
		return
	}

	weights := map[string]float64{}
	if tk.HeatWeightsJSON != "" {
		_ = json.Unmarshal([]byte(tk.HeatWeightsJSON), &weights)
	}
	client, err := tikhub.New(tikhub.Config{
		BaseURL: tk.BaseURL, APIKey: decryptSecret(tk.APIKey), ProxyURL: tk.ProxyURL, HeatWeights: weights,
	})
	if err != nil {
		s.failCollection(batchID, err.Error())
		return
	}
	limit := batch.Limit
	if limit < 1 {
		limit = 40
	}
	if limit > batch.Pages*40 {
		limit = batch.Pages * 40
	}
	result, err := client.Search(ctx, batch.Platform, batch.Keyword, batch.Pages, limit, batch.ContentType, batch.PublishedDays)
	if err != nil {
		s.failCollection(batchID, err.Error())
		return
	}
	if result.Items, err = s.persistCollectionCovers(ctx, batch, result.Items); err != nil {
		s.failCollection(batchID, "采集封面转存失败："+err.Error())
		return
	}
	items := make([]models.CollectionItem, 0, len(result.Items))
	for i, item := range result.Items {
		metrics, _ := json.Marshal(item.Metrics)
		raw, _ := json.Marshal(item.Raw)
		if len(raw) > 4<<20 {
			raw = []byte(`{"truncated":true}`)
		}
		items = append(items, models.CollectionItem{
			BatchID: batch.ID, OwnerUserID: batch.OwnerUserID, Platform: batch.Platform,
			ExternalID: item.ExternalID, Title: item.Title, Description: item.Description,
			Author: item.Author, Heat: item.Heat, URL: item.URL, CoverURL: item.CoverURL,
			CoverObjectKey: item.CoverObjectKey,
			MediaURL:       item.MediaURL, ContentType: item.ContentType, Duration: item.Duration,
			PublishedAt: item.PublishedAt, MetricsJSON: string(metrics), RawJSON: string(raw),
			Seed: i % 6, Saved: true,
		})
	}
	if err := s.finishCollection(batchID, items, result.PagesFetched, "tikhub", result.Note); err != nil {
		s.failCollection(batchID, "采集结果落库失败："+err.Error())
	}
}

func (s *Server) persistCollectionCovers(ctx context.Context, batch models.CollectionBatch, items []tikhub.Item) ([]tikhub.Item, error) {
	if len(items) == 0 {
		return items, nil
	}
	client := egress.MediaClient(15 * time.Second)
	workerCount := 4
	if len(items) < workerCount {
		workerCount = len(items)
	}
	jobs := make(chan int, len(items))
	for index := range items {
		jobs <- index
	}
	close(jobs)
	var wg sync.WaitGroup
	for w := 0; w < workerCount; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				if ctx.Err() != nil {
					return
				}
				coverURL := strings.TrimSpace(items[index].CoverURL)
				if coverURL == "" || len(items[index].ExternalID) == 0 {
					continue
				}
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, coverURL, nil)
				if err != nil {
					continue
				}
				resp, err := client.Do(req)
				if err != nil {
					continue
				}
				raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
				resp.Body.Close()
				if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 || len(raw) == 0 {
					continue
				}
				ext := extensionForMIME(resp.Header.Get("Content-Type"), coverURL)
				raw, ext = normalizeStoredImage(ctx, raw, resp.Header.Get("Content-Type"), ext)
				key := newObjectKey(fmt.Sprintf("collection/%d/covers", batch.ID), ext)
				contentType := resp.Header.Get("Content-Type")
				if ext == ".jpg" && !strings.Contains(contentType, "jpeg") {
					contentType = "image/jpeg"
				}
				if err := s.putObject(ctx, key, bytes.NewReader(raw), int64(len(raw)), contentType); err != nil {
					continue
				}
				items[index].CoverURL = s.objectURL(key)
				items[index].CoverObjectKey = key
			}
		}()
	}
	wg.Wait()
	return items, nil
}

func (s *Server) finishCollection(batchID uint, items []models.CollectionItem, pages int, mode, note string) error {
	return s.DB.Transaction(func(tx *gorm.DB) error {
		var batch models.CollectionBatch
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&batch, batchID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if batch.CreditsSettled || batch.Status == "cancelled" {
			return nil
		}
		if pages < 0 {
			pages = 0
		}
		unit := int64(0)
		if batch.Pages > 0 {
			unit = batch.CreditsCharged / int64(batch.Pages)
		}
		actual := int64(pages) * unit
		if actual > batch.CreditsCharged {
			actual = batch.CreditsCharged
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].Heat > items[j].Heat })
		if len(items) > 0 {
			if err := tx.Create(&items).Error; err != nil {
				return err
			}
		}
		detail, _ := json.Marshal(map[string]interface{}{
			"platform": batch.Platform, "pagesFetched": pages, "unitCredits": unit,
			"keyword": batch.Keyword, "itemCount": len(items), "mode": mode,
		})
		if batch.CreditsCharged > 0 {
			if err := s.settleCredits(tx, batch.OwnerUserID, batch.CreditsCharged, actual, "tikhub_collect", fmt.Sprint(batch.ID), fmt.Sprintf("%s采集 %d 页", collectionPlatformNames[batch.Platform], pages), string(detail)); err != nil {
				return err
			}
		}
		return tx.Model(&batch).Updates(map[string]interface{}{
			"status": "succeeded", "pages_fetched": pages, "credits_charged": actual,
			"credits_settled": true, "item_count": len(items), "mode": mode,
			"error_message": truncateRunes(note, 700),
		}).Error
	})
}

func (s *Server) failCollection(batchID uint, message string) error {
	message = truncateRunes(message, 700)
	return s.DB.Transaction(func(tx *gorm.DB) error {
		var batch models.CollectionBatch
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&batch, batchID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if batch.CreditsSettled {
			return nil
		}
		if batch.CreditsCharged > 0 {
			if err := s.refundReserved(tx, batch.OwnerUserID, batch.CreditsCharged, "tikhub_collect", fmt.Sprint(batch.ID), "采集失败，全额退回预冻结积分"); err != nil {
				return err
			}
		}
		return tx.Model(&batch).Updates(map[string]interface{}{
			"status": "failed", "credits_charged": 0, "credits_settled": true,
			"error_message": message,
		}).Error
	})
}

func extensionForMIME(contentType, sourceURL string) string {
	if extensions, err := mime.ExtensionsByType(strings.Split(contentType, ";")[0]); err == nil && len(extensions) > 0 {
		return extensions[0]
	}
	ext := strings.ToLower(path.Ext(sourceURL))
	if ext != "" && len(ext) <= 6 {
		return ext
	}
	return ".jpg"
}
