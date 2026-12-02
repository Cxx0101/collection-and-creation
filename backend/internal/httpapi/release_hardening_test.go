package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"sparkstudio/backend/internal/models"
)

func TestAdminStatsCountsMatchingRows(t *testing.T) {
	db := workflowTestDB(t)
	if err := db.AutoMigrate(&models.PaymentOrder{}); err != nil {
		t.Fatal(err)
	}
	var usersBefore, activeBefore int64
	users := db.Model(&models.User{}).Where("role = ?", "user")
	if err := users.Count(&usersBefore).Error; err != nil {
		t.Fatal(err)
	}
	if err := users.Where("status = ?", "active").Count(&activeBefore).Error; err != nil {
		t.Fatal(err)
	}
	for _, user := range []models.User{
		{Phone: "18000000301", Role: "admin", Status: "active"},
		{Phone: "18000000302", Role: "user", Status: "active"},
		{Phone: "18000000303", Role: "user", Status: "disabled"},
	} {
		saveReadinessFixture(t, db, &user)
	}
	server := &Server{DB: db}
	router := gin.New()
	router.GET("/stats", server.AdminStats)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/stats", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("stats status = %d body %s", response.Code, response.Body.String())
	}
	var result struct {
		Data struct {
			TotalUsers  int64 `json:"totalUsers"`
			ActiveUsers int64 `json:"activeUsers"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Data.TotalUsers != usersBefore+2 || result.Data.ActiveUsers != activeBefore+1 {
		t.Fatalf("unexpected stats: %+v", result.Data)
	}
}

func releaseAdminContext(t *testing.T, server *Server, user *models.User, method, path, body string, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user", user) })
	switch method {
	case http.MethodPost:
		router.POST(path, handler)
	case http.MethodPut:
		router.PUT(path, handler)
	default:
		t.Fatalf("unsupported method %s", method)
	}
	res := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(res, req)
	return res
}

func TestAdminUpdateSettingsRejectsUnknownKeysAndBadValues(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db}
	admin := models.User{Phone: "18000000201", Role: "admin", Status: "active"}
	saveReadinessFixture(t, db, &admin)
	seed := models.SystemSetting{Key: "registration.giftCredits", Value: "100"}
	saveReadinessFixture(t, db, &seed)

	res := releaseAdminContext(t, server, &admin, http.MethodPut, "/settings",
		`{"settings":{"server.egressIp":"1.2.3.4"}}`, server.AdminUpdateSettings)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("unknown key status = %d", res.Code)
	}
	res = releaseAdminContext(t, server, &admin, http.MethodPut, "/settings",
		`{"settings":{"registration.enabled":"yes"}}`, server.AdminUpdateSettings)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("non-boolean status = %d", res.Code)
	}
	res = releaseAdminContext(t, server, &admin, http.MethodPut, "/settings",
		`{"settings":{"registration.giftCredits":"-5"}}`, server.AdminUpdateSettings)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("negative gift status = %d", res.Code)
	}
	res = releaseAdminContext(t, server, &admin, http.MethodPut, "/settings",
		`{"settings":{"models.defaultImage":"no-such-model"}}`, server.AdminUpdateSettings)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("missing default model status = %d", res.Code)
	}
	var check models.SystemSetting
	if err := db.Where("`key` = ?", "registration.giftCredits").First(&check).Error; err != nil || check.Value != "100" {
		t.Fatalf("gift credits mutated: %+v err %v", check, err)
	}
	res = releaseAdminContext(t, server, &admin, http.MethodPut, "/settings",
		`{"settings":{"registration.giftCredits":"120","registration.enabled":"false"}}`, server.AdminUpdateSettings)
	if res.Code != http.StatusOK {
		t.Fatalf("valid save status = %d body %s", res.Code, res.Body.String())
	}
	if err := db.Where("`key` = ?", "registration.giftCredits").First(&check).Error; err != nil || check.Value != "120" {
		t.Fatalf("gift credits not saved: %+v err %v", check, err)
	}
}

func TestAdminMarkPaidRequiresRealTradeNumber(t *testing.T) {
	db := workflowTestDB(t)
	if err := db.AutoMigrate(&models.PaymentOrder{}, &models.PaymentTrade{}); err != nil {
		t.Fatal(err)
	}
	server := &Server{DB: db}
	admin := models.User{Phone: "18000000202", Role: "admin", Status: "active"}
	user := models.User{Phone: "18000000203", Status: "active"}
	saveReadinessFixture(t, db, &admin)
	saveReadinessFixture(t, db, &user)
	order := models.PaymentOrder{OrderNo: "release-manual-1", UserID: user.ID, Status: "pending", Gateway: "direct",
		Channel: "alipay", AmountCents: 198, Credits: 10, ExpiresAt: time.Now().Add(-time.Minute)}
	other := models.PaymentOrder{OrderNo: "release-manual-2", UserID: user.ID, Status: "pending", Gateway: "direct",
		Channel: "alipay", AmountCents: 198, Credits: 10, ExpiresAt: time.Now().Add(time.Hour)}
	saveReadinessFixture(t, db, &order)
	saveReadinessFixture(t, db, &other)

	res := releaseAdminContext(t, server, &admin, http.MethodPost, "/orders/:id/mark-paid", `{}`, server.AdminMarkPaid)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("empty trade number status = %d", res.Code)
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user", &admin) })
	router.POST("/orders/:id/mark-paid", server.AdminMarkPaid)
	markPaid := func(id uint, tradeNo string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/orders/%d/mark-paid", id),
			strings.NewReader(fmt.Sprintf(`{"tradeNo":%q}`, tradeNo)))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(res, req)
		return res
	}
	if res := markPaid(order.ID, "manual-trade-001"); res.Code != http.StatusOK {
		t.Fatalf("manual settle status = %d body %s", res.Code, res.Body.String())
	}
	if res := markPaid(other.ID, "manual-trade-001"); res.Code != http.StatusBadRequest {
		t.Fatalf("duplicate trade number status = %d", res.Code)
	}
	var paid models.PaymentOrder
	if err := db.Where("order_no = ?", order.OrderNo).First(&paid).Error; err != nil || paid.ExternalTradeNo != "manual-trade-001" {
		t.Fatalf("paid order = %+v err %v", paid, err)
	}
	var fresh models.User
	if err := db.First(&fresh, user.ID).Error; err != nil || fresh.Credits != 10 {
		t.Fatalf("user credits = %d err %v", fresh.Credits, err)
	}
}

func TestResolveStudioModelRejectsUnavailableExplicitChoice(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db}
	user := models.User{Phone: "18000000204", Status: "active"}
	saveReadinessFixture(t, db, &user)
	provider := models.ProviderConfig{Provider: "openai", DisplayName: "Mask test", BaseURL: "https://models.example.test/v1", Enabled: true,
		Models: []models.ProviderModel{
			{ModelID: "mask-test-image", DisplayName: "Image", Capability: "image", Unit: "张", Credits: 10, Enabled: true},
			{ModelID: "mask-test-video", DisplayName: "Video", Capability: "video", Unit: "秒", Credits: 20, Enabled: true},
		}}
	saveReadinessFixture(t, db, &provider)

	if _, _, _, err := server.resolveStudioModel(user.ID, "platform", "ghost-model", "image"); err == nil {
		t.Fatal("missing explicit model silently fell back")
	}
	if _, _, _, err := server.resolveStudioModel(user.ID, "platform", "mask-test-video", "image"); err == nil {
		t.Fatal("capability mismatch silently fell back")
	}
	model, custom, protocol, err := server.resolveStudioModel(user.ID, "platform", "mask-test-image", "image")
	if err != nil || model == nil || custom != nil || protocol != "openai" {
		t.Fatalf("explicit model = %+v custom %v protocol %q err %v", model, custom, protocol, err)
	}
	model, _, protocol, err = server.resolveStudioModel(user.ID, "platform", "", "image")
	if err != nil || model == nil || model.ModelID != "mask-test-image" || protocol != "openai" {
		t.Fatalf("default fallback = %+v protocol %q err %v", model, protocol, err)
	}
}

func TestWorkflowEditBlockedWhileRunning(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db}
	user := models.User{Phone: "18000000205", Status: "active", Credits: 100}
	saveReadinessFixture(t, db, &user)
	provider := models.ProviderConfig{Provider: "openai", DisplayName: "Workflow edit test", BaseURL: "https://models.example.test/v1", Enabled: true,
		Models: []models.ProviderModel{{ModelID: "workflow-edit-image", DisplayName: "Image", Capability: "image", Unit: "张", Credits: 8, Enabled: true}}}
	saveReadinessFixture(t, db, &provider)
	workflow, err := server.workflowFromRequest(user.ID, workflowReq{
		Name: "运行中不可修改", Schedule: "daily", Enabled: true,
		Settings: workflowSettings{Generation: &workflowGeneration{ModelID: "workflow-edit-image", Prompt: "生成测试图", Count: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	saveReadinessFixture(t, db, &workflow)
	run := models.WorkflowRun{WorkflowID: workflow.ID, OwnerUserID: user.ID, Trigger: "manual", Status: "running", Stage: "generate"}
	saveReadinessFixture(t, db, &run)

	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("user", &user) })
	router.PUT("/workflows/:id", server.UpdateWorkflow)
	router.PATCH("/workflows/:id/enabled", server.UpdateWorkflowEnabled)
	body := `{"name":"改名","schedule":"daily","enabled":true,"settings":{"generation":{"modelId":"workflow-edit-image","prompt":"新提示词","count":1}}}`
	res := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/workflows/%d", workflow.ID), strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(res, req)
	if res.Code != http.StatusConflict {
		t.Fatalf("update while running status = %d body %s", res.Code, res.Body.String())
	}
	res = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/workflows/%d/enabled", workflow.ID), strings.NewReader(`{"enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(res, req)
	if res.Code != http.StatusConflict {
		t.Fatalf("disable while running status = %d body %s", res.Code, res.Body.String())
	}
	if err := db.Model(&run).Update("status", "succeeded").Error; err != nil {
		t.Fatal(err)
	}
	res = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/workflows/%d/enabled", workflow.ID), strings.NewReader(`{"enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("disable after finish status = %d body %s", res.Code, res.Body.String())
	}
}
