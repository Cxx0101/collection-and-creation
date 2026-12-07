package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"sparkstudio/backend/internal/models"
)

var errCloneCaptionUnavailable = errors.New("当前记录无法重写文案，请刷新并确认已生成的图片完整")

func (s *Server) RetryClonePhotoCaption(c *gin.Context) {
	var request struct {
		Revision int `json:"revision"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		FailBind(c, err, "重写参数格式错误")
		return
	}
	if request.Revision < 0 {
		Fail(c, 400, "重写参数无效")
		return
	}
	id, ownerID := IDParam(c, "id"), CurrentUser(c).ID
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var job models.StudioJob
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND owner_user_id = ? AND tool = ?", id, ownerID, "clone_photo").First(&job).Error; err != nil {
			return err
		}
		var params map[string]interface{}
		if err := json.Unmarshal([]byte(job.ParamsJSON), &params); err != nil {
			return err
		}
		revision := numberAsInt(params["captionRetryRevision"])
		if boolAsBool(params["captionRetryPending"]) && revision == request.Revision+1 {
			return nil
		}
		count := numberAsInt(params["count"])
		if job.Status != "succeeded" || !job.CreditsSettled || numberAsInt(params["version"]) != cloneParityVersion ||
			firstText(params["photoCaptionError"]) == "" || count < 1 || job.ResultCount != count ||
			revision != request.Revision {
			return errCloneCaptionUnavailable
		}
		if _, err := cloneCaptionAssets(tx, job, count); err != nil {
			return err
		}
		params["captionRetryPending"], params["captionRetryRevision"] = true, revision+1
		params["stage"] = "photo_caption"
		encoded, err := json.Marshal(params)
		if err != nil {
			return err
		}
		return tx.Model(&job).Updates(map[string]interface{}{
			"status": "queued", "params_json": string(encoded), "started_at": nil, "completed_at": nil,
		}).Error
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		Fail(c, 404, "图文复刻记录不存在")
	case errors.Is(err, errCloneCaptionUnavailable):
		Fail(c, 409, err.Error())
	case err != nil:
		FailWithError(c, 500, "重写任务提交失败", err)
	default:
		OK(c, gin.H{"id": id})
	}
}

func cloneCaptionAssets(db *gorm.DB, job models.StudioJob, count int) ([]models.Asset, error) {
	var images []models.Asset
	err := db.Where("job_id = ? AND owner_user_id = ? AND kind = ? AND object_key <> ''",
		job.ID, job.OwnerUserID, "image").Order("id asc").Find(&images).Error
	if err != nil {
		return nil, err
	}
	if len(images) != count {
		return nil, errCloneCaptionUnavailable
	}
	return images, nil
}

func (s *Server) processClonePhotoCaptionRetry(ctx context.Context, job models.StudioJob, params map[string]interface{}) {
	defer func() {
		if reason := recover(); reason != nil {
			params["photoCaptionError"] = "重写文案时任务异常终止"
		}
		delete(params, "captionRetryPending")
		params["stage"] = "completed"
		encoded, err := json.Marshal(params)
		if err == nil {
			err = s.DB.Model(&job).Where("status = ?", "running").Updates(map[string]interface{}{
				"status": "succeeded", "params_json": string(encoded), "completed_at": time.Now(),
			}).Error
		}
		if err != nil {
			fmt.Printf("保存图文复刻文案失败，任务 %d：%v\n", job.ID, err)
		}
	}()
	images, err := cloneCaptionAssets(s.DB, job, numberAsInt(params["count"]))
	if err == nil {
		provider, providerErr := s.cloneUnderstandingProvider(job, params)
		err = providerErr
		if err == nil {
			s.completeClonePhotoCopy(ctx, provider, params, images)
		}
	}
	if err != nil {
		params["photoCaptionError"] = truncateRunes(err.Error(), 500)
	}
}
