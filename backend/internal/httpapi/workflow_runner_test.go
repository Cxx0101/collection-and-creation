package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	mysqldriver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"sparkstudio/backend/internal/models"
)

func TestWorkflowScheduleUsesBeijingTime(t *testing.T) {
	now := time.Date(2026, 11, 30, 0, 58, 0, 0, time.UTC)
	for _, example := range []struct {
		schedule string
		want     time.Time
	}{
		{"daily", time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC)},
		{"weekly", time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)},
		{"hourly", time.Date(2026, 11, 29, 22, 0, 0, 0, time.UTC)},
		{"manual", time.Time{}},
	} {
		if actual := previousWorkflowSchedule(example.schedule, now); !actual.Equal(example.want) {
			t.Errorf("%s slot = %v, want %v", example.schedule, actual, example.want)
		}
	}
}

func TestCustomWorkflowSchedule(t *testing.T) {
	monday := time.Date(2026, 11, 30, 10, 11, 0, 0, workflowTimeZone)
	sunday := int(time.Sunday)
	for _, example := range []struct {
		kind     string
		config   workflowSchedule
		want     time.Time
		followup time.Time
	}{
		{"once", workflowSchedule{DateTime: "2026-11-30T10:30"}, monday.Add(19 * time.Minute), time.Time{}},
		{"daily", workflowSchedule{Time: "11:42"}, monday.Add(91 * time.Minute), monday.Add(91*time.Minute + 24*time.Hour)},
		{"weekly", workflowSchedule{Time: "06:25", Weekday: &sunday},
			time.Date(2026, 12, 6, 6, 25, 0, 0, workflowTimeZone), time.Date(2026, 12, 13, 6, 25, 0, 0, workflowTimeZone)},
		{"interval", workflowSchedule{IntervalMinutes: 17}, monday.Add(17 * time.Minute), monday.Add(34 * time.Minute)},
	} {
		t.Run(example.kind, func(t *testing.T) {
			encoded, _ := json.Marshal(example.config)
			row := models.Workflow{Schedule: example.kind, ScheduleJSON: string(encoded), Enabled: true, ScheduleSince: &monday}
			due, next := workflowScheduleTimes(row, example.want.Add(-time.Second))
			if !due.IsZero() || !next.Equal(example.want) {
				t.Fatalf("before slot: due %v, next %v, want next %v", due, next, example.want)
			}
			due, next = workflowScheduleTimes(row, example.want)
			if !due.Equal(example.want) || !next.Equal(example.want) {
				t.Fatalf("at slot: due %v, next %v, want %v", due, next, example.want)
			}
			row.LastScheduleAt = &due
			due, next = workflowScheduleTimes(row, example.want.Add(time.Second))
			if !due.IsZero() || !next.Equal(example.followup) {
				t.Fatalf("used slot: due %v, next %v, want next %v", due, next, example.followup)
			}
		})
	}
	if _, err := normalizeWorkflowSchedule("daily", workflowSchedule{Time: "24:00"}); err == nil {
		t.Fatal("invalid clock was accepted")
	}
	if _, err := normalizeWorkflowSchedule("interval", workflowSchedule{IntervalMinutes: 43201}); err == nil {
		t.Fatal("out-of-range interval was accepted")
	}
}

func TestWorkflowValidationRejectsLegacyAndInvalidCollection(t *testing.T) {
	if _, err := decodeWorkflowSettings(`["trigger","clone_video","archive"]`); err == nil {
		t.Fatal("legacy steps should require configuration")
	}
	invalid := workflowSettings{Collection: &createBatchReq{
		Platform: "douyin", Pages: 1, Limit: 41, Keyword: "户外背包", ContentType: "video",
	}}
	if err := validateWorkflowSettings(&invalid); err == nil {
		t.Fatal("one page must not request more than 40 results")
	}
	unitPriced := &models.ProviderModel{Unit: "次", Credits: 12}
	if got := studioGenerationCredits(unitPriced, "image", "", 3, 1); got != 12 {
		t.Fatalf("per-call credits = %d, want 12", got)
	}
}

func workflowTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("WORKFLOW_TEST_DSN")
	if dsn == "" {
		t.Skip("set WORKFLOW_TEST_DSN to an empty MySQL workflow test schema")
	}
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil || !strings.HasPrefix(config.DBName, "sparkstudio_workflow_test_") {
		t.Fatal("workflow integration test requires an isolated sparkstudio_workflow_test_ schema")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(
		&models.User{}, &models.Workflow{}, &models.WorkflowRun{}, &models.TikhubConfig{}, &models.SystemSetting{},
		&models.ProviderConfig{}, &models.ProviderModel{}, &models.CollectionBatch{}, &models.CollectionItem{},
		&models.StudioJob{}, &models.Asset{}, &models.CreditTransaction{}, &models.StorageConfig{},
	); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestWorkflowCollectGeneratePersistsProgressAndSettlesCredits(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db}
	user := models.User{Phone: "18000000001", Credits: 100, Status: "active"}
	provider := models.ProviderConfig{
		Provider: "openai", DisplayName: "Workflow test", BaseURL: "https://models.example.test/v1", Enabled: true, APIKey: "mock-image-key",
		Models: []models.ProviderModel{{ModelID: "workflow-test-image", DisplayName: "Test image", Capability: "image", Unit: "张", Credits: 8, Enabled: true}},
	}
	channel := models.TikhubConfig{Enabled: true, APIKey: "mock-collection-key", CreditsPerPage: 10}
	for _, row := range []interface{}{&user, &provider, &channel} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	workflow, err := server.workflowFromRequest(user.ID, workflowReq{
		Name: "Outdoor workflow", Schedule: "daily", Enabled: true,
		Settings: workflowSettings{
			Collection: &createBatchReq{Platform: "douyin", Keyword: "户外背包", Pages: 2, Limit: 40, ContentType: "video"},
			Generation: &workflowGeneration{ModelID: "workflow-test-image", Prompt: "生成露营主题主图", Count: 2},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&workflow).Error; err != nil {
		t.Fatal(err)
	}
	var attempts [2]models.WorkflowRun
	var failures [2]error
	var requests sync.WaitGroup
	for index := range attempts {
		requests.Add(1)
		go func(index int) {
			defer requests.Done()
			attempts[index], failures[index] = server.enqueueWorkflowRun(user.ID, workflow.ID, "manual", time.Now())
		}(index)
	}
	requests.Wait()
	var run models.WorkflowRun
	conflicts := 0
	for index, err := range failures {
		switch {
		case err == nil:
			run = attempts[index]
		case errors.Is(err, errWorkflowRunning):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if run.ID == 0 || conflicts != 1 || workflow.EstimatedCredits != 36 {
		t.Fatalf("run = %+v, conflicts = %d, estimate = %d", run, conflicts, workflow.EstimatedCredits)
	}
	progress := func() {
		t.Helper()
		if err := server.advanceWorkflowRun(context.Background(), run.ID); err != nil {
			t.Fatal(err)
		}
		if err := db.First(&run, run.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	progress()
	progress()
	if run.Status != "running" || run.CollectionID == 0 || run.StudioJobID != 0 {
		t.Fatalf("collect phase = %+v", run)
	}
	items := []models.CollectionItem{{OwnerUserID: user.ID, BatchID: run.CollectionID, Title: "雪山轻量徒步", Heat: 99}}
	if err := server.finishCollection(run.CollectionID, items, 1, "tikhub", ""); err != nil {
		t.Fatal(err)
	}
	progress()
	progress()
	progress()
	if run.Stage != "generate" || run.StudioJobID == 0 || run.CollectionCount != 1 || run.CreditsUsed != 10 {
		t.Fatalf("generate phase = %+v", run)
	}
	var job models.StudioJob
	if err := db.First(&job, run.StudioJobID).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(job.Prompt, "雪山轻量徒步") || !strings.Contains(job.Prompt, "生成露营主题主图") {
		t.Fatalf("generation prompt did not use the configured and collected content: %q", job.Prompt)
	}
	if err := db.Model(&job).Update("status", "running").Error; err != nil {
		t.Fatal(err)
	}
	if err := server.finishStudioSuccess(job.ID, []models.Asset{
		{OwnerUserID: user.ID, JobID: job.ID, Name: "first", Kind: "image"},
		{OwnerUserID: user.ID, JobID: job.ID, Name: "second", Kind: "image"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	progress()
	progress()
	if run.Status != "succeeded" || run.AssetCount != 2 || run.CreditsUsed != 26 {
		t.Fatalf("finished run = %+v", run)
	}
	if err := db.First(&user, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if user.Credits != 74 || user.FrozenCredits != 0 || user.TotalConsumed != 26 {
		t.Fatalf("credits after settlement = %d available, %d frozen, %d consumed", user.Credits, user.FrozenCredits, user.TotalConsumed)
	}
	var batches, jobs int64
	if err := db.Model(&models.CollectionBatch{}).Where("owner_user_id = ?", user.ID).Count(&batches).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&models.StudioJob{}).Where("owner_user_id = ?", user.ID).Count(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if batches != 1 || jobs != 1 {
		t.Fatalf("got %d batches and %d jobs, want one each", batches, jobs)
	}
}

func TestWorkflowCustomScheduleCreatesStudioAndCloneJobs(t *testing.T) {
	db := workflowTestDB(t)
	mockProvider := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.Method + " " + request.URL.Path {
		case "POST /chat/completions":
			response.Header().Set("Content-Type", "application/json")
			_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"# 秋季穿搭\n\n搭配一件轻薄外套。"}}]}`))
		case "POST /contents/generations/tasks":
			var payload struct {
				Content []struct {
					Role     string            `json:"role"`
					ImageURL map[string]string `json:"image_url"`
				} `json:"content"`
			}
			if json.NewDecoder(request.Body).Decode(&payload) != nil || len(payload.Content) != 2 ||
				payload.Content[1].Role != "first_frame" || !strings.HasPrefix(payload.Content[1].ImageURL["url"], "data:image/png;base64,") {
				http.Error(response, "expected the stored image as the first frame", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(response).Encode(map[string]string{"id": "mock-video"})
		case "GET /contents/generations/tasks/mock-video":
			_ = json.NewEncoder(response).Encode(map[string]interface{}{
				"status": "succeeded", "content": map[string]string{"video_url": "http://" + request.Host + "/mock.mp4"},
			})
		case "GET /mock.mp4":
			response.Header().Set("Content-Type", "video/mp4")
			_, _ = response.Write([]byte("mock video data"))
		default:
			http.NotFound(response, request)
		}
	}))
	defer mockProvider.Close()
	server := &Server{DB: db, UploadDir: t.TempDir(), PublicURL: "http://localhost"}
	user := models.User{Phone: "18000000002", Credits: 200, Status: "active"}
	provider := models.ProviderConfig{
		Provider: "openai", DisplayName: "Workflow mock", Enabled: true, APIKey: "mock-workflow-token",
		BaseURL: mockProvider.URL,
		Models: []models.ProviderModel{
			{ModelID: "mock-workflow-text", DisplayName: "Test text", Capability: "understanding", Unit: "次", Credits: 3, Enabled: true},
			{ModelID: "mock-workflow-photo", DisplayName: "Test photo", Capability: "image", Unit: "张", Credits: 5, Enabled: true},
		},
	}
	for _, row := range []interface{}{&user, &provider} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	videoProvider := models.ProviderConfig{
		Provider: "ark", DisplayName: "Workflow video mock", Enabled: true, APIKey: provider.APIKey,
		BaseURL: mockProvider.URL,
		Models: []models.ProviderModel{{ModelID: "mock-seedance-2-0", DisplayName: "Test video", Capability: "video",
			Unit: "秒", Credits: 2, Credits720P: 3, Enabled: true}},
	}
	if err := db.Create(&videoProvider).Error; err != nil {
		t.Fatal(err)
	}
	image := models.Asset{OwnerUserID: user.ID, Name: "Reference", Kind: "image", MimeType: "image/png", ObjectKey: "uploads/test.png"}
	const imageData = "mock image data"
	if err := server.putObject(context.Background(), image.ObjectKey, strings.NewReader(imageData), int64(len(imageData)), image.MimeType); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&image).Error; err != nil {
		t.Fatal(err)
	}
	progress := func(t *testing.T, run *models.WorkflowRun) {
		t.Helper()
		if err := server.advanceWorkflowRun(context.Background(), run.ID); err != nil {
			t.Fatal(err)
		}
		if err := db.First(run, run.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	claimJob := func(t *testing.T, id uint) models.StudioJob {
		t.Helper()
		var job models.StudioJob
		if err := db.First(&job, id).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&job).Update("status", "running").Error; err != nil {
			t.Fatal(err)
		}
		return job
	}
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, workflowTimeZone)
	for _, example := range []struct {
		name       string
		generation workflowGeneration
	}{
		{"article", workflowGeneration{Tool: "article", ModelID: "mock-workflow-text", Prompt: "撰写秋季搭配文章"}},
		{"product", workflowGeneration{Tool: "product", ModelID: "mock-seedance-2-0", Prompt: "展示商品", Duration: 10, ReferenceIDs: []uint{image.ID}}},
		{"clone", workflowGeneration{Tool: "clone_photo", ModelID: "mock-workflow-photo", Count: 2, SourceURL: "https://www.xiaohongshu.com/explore/test-note", TargetPlatform: "douyin"}},
	} {
		t.Run(example.name, func(t *testing.T) {
			workflow, err := server.workflowFromRequest(user.ID, workflowReq{
				Name: example.name, Schedule: "once", ScheduleConfig: workflowSchedule{DateTime: "2026-12-01T12:20"}, Enabled: true,
				Settings: workflowSettings{Generation: &example.generation},
			})
			if err != nil {
				t.Fatal(err)
			}
			workflow.ScheduleSince = &base
			if err := db.Create(&workflow).Error; err != nil {
				t.Fatal(err)
			}
			fireAt := base.Add(20 * time.Minute)
			run, err := server.enqueueWorkflowRun(user.ID, workflow.ID, "schedule", fireAt.Add(-time.Second))
			if err != nil || run.ID != 0 {
				t.Fatalf("early run = %+v, error = %v", run, err)
			}
			run, err = server.enqueueWorkflowRun(user.ID, workflow.ID, "schedule", fireAt)
			if err != nil || run.ID == 0 {
				t.Fatalf("scheduled run = %+v, error = %v", run, err)
			}
			progress(t, &run)
			if example.name == "clone" {
				analysis := claimJob(t, run.AnalysisJobID)
				if analysis.Tool != "clone_analyze" || analysis.CreditsCharged != 3 || run.StudioJobID != 0 {
					t.Fatalf("bad analysis job: %+v", analysis)
				}
				result := cloneAnalyzeResult{
					Version: cloneParityVersion, Mode: "photo", TargetPlatform: "douyin", Platform: "xiaohongshu",
					Title: "测试原帖", Summary: "测试原帖的逐页结构", SourceImageKeys: []string{"uploads/source.png"},
					Scenes: []cloneAnalyzeScene{{Title: "封面"}, {Title: "第二页"}},
				}
				if err := server.finishCloneAnalyzeSuccess(analysis.ID, result); err != nil {
					t.Fatal(err)
				}
				progress(t, &run)
				progress(t, &run)
			}
			if run.StudioJobID == 0 {
				t.Fatalf("render was not queued: %+v", run)
			}
			render := claimJob(t, run.StudioJobID)
			if render.Tool != example.generation.Tool {
				t.Fatalf("got tool %q, want %q", render.Tool, example.generation.Tool)
			}
			if example.name != "clone" {
				server.processStudioJob(context.Background(), render.ID)
				progress(t, &run)
				expectedCredits := int64(3)
				if example.name == "product" {
					expectedCredits = 30
				}
				if run.Status != "succeeded" || run.CreditsUsed != expectedCredits || run.AssetCount != 1 {
					t.Fatalf("studio run = %+v", run)
				}
			} else {
				var params map[string]interface{}
				if err := json.Unmarshal([]byte(render.ParamsJSON), &params); err != nil {
					t.Fatal(err)
				}
				if run.CreditsUsed != 3 || render.CreditsCharged != 10 || numberAsInt(params["analysisJobId"]) != int(run.AnalysisJobID) ||
					numberAsInt(params["version"]) != cloneParityVersion || len(parseCloneSceneInputs(params)) != 2 || params["platform"] != "douyin" {
					t.Fatalf("clone job did not preserve the analysis: %+v, %v", run, params)
				}
				if err := server.recoverStudioJobs(); err != nil {
					t.Fatal(err)
				}
				progress(t, &run)
				if run.Status != "failed" || run.CreditsUsed != 3 {
					t.Fatalf("interrupted render failed to preserve the analysis cost: %+v", run)
				}
			}
			repeated, err := server.enqueueWorkflowRun(user.ID, workflow.ID, "schedule", fireAt.Add(time.Hour))
			if err != nil || repeated.ID != 0 {
				t.Fatalf("single execution ran twice: %+v, %v", repeated, err)
			}
		})
	}
	if err := db.First(&user, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if user.Credits != 164 || user.FrozenCredits != 0 || user.TotalConsumed != 36 {
		t.Fatalf("wrong balance after failure recovery: %d available, %d frozen, %d consumed", user.Credits, user.FrozenCredits, user.TotalConsumed)
	}
}
