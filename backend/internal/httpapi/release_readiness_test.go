package httpapi

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"sparkstudio/backend/internal/models"
)

func TestInvalidRouteIDIsRejectedBeforeHandler(t *testing.T) {
	router := gin.New()
	(&Server{}).RegisterRoutes(router)
	for _, path := range []string{
		"/api/v1/admin/users/0", "/api/v1/admin/users/invalid",
		"/api/v1/admin/users/18446744073709551616", "/api/v1/admin/providers/1/models/0",
	} {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodDelete, path, nil))
		if res.Code != http.StatusBadRequest {
			t.Errorf("%s returned %d, want 400", path, res.Code)
		}
	}
}

func TestSettlementAcceptsVerifiedLatePaymentOnce(t *testing.T) {
	db := workflowTestDB(t)
	if err := db.AutoMigrate(&models.PaymentOrder{}, &models.PaymentTrade{}); err != nil {
		t.Fatal(err)
	}
	server := &Server{DB: db}
	user := models.User{Phone: "18000000090", Status: "active"}
	saveReadinessFixture(t, db, &user)
	expired := time.Now().Add(-time.Minute)
	buildOrder := func(no, gateway string) models.PaymentOrder {
		return models.PaymentOrder{OrderNo: no, UserID: user.ID, Status: "pending", Gateway: gateway,
			Channel: "alipay", AmountCents: 198, Credits: 10, ExpiresAt: expired}
	}
	order := buildOrder("release-verified", "direct")
	other := buildOrder("release-duplicate", "direct")
	mock := buildOrder("release-expired-mock", "mock")
	for _, row := range []*models.PaymentOrder{&order, &other, &mock} {
		saveReadinessFixture(t, db, row)
	}
	if _, err := server.settlePaidOrder(mock.OrderNo, "alipay", "mock", 198, "mock"); err != errPaymentExpired {
		t.Fatalf("expired mock = %v", err)
	}
	if _, err := server.settlePaidOrder(order.OrderNo, "alipay", "foreign", 198, "fyepay_notify"); err == nil {
		t.Fatal("accepted payment from the wrong gateway")
	}
	if _, err := server.settlePaidOrder(order.OrderNo, "alipay", "foreign", 0, "alipay_notify"); err == nil {
		t.Fatal("accepted zero payment amount")
	}
	var wait sync.WaitGroup
	attempts := make(chan error, 2)
	for _, no := range []string{order.OrderNo, other.OrderNo} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := server.settlePaidOrder(no, "alipay", "release-test-payment", 198, "alipay_notify")
			attempts <- err
		}()
	}
	wait.Wait()
	close(attempts)
	var successes int
	for err := range attempts {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful settlements for one trade", successes)
	}
	var paid models.PaymentOrder
	if err := db.Where("user_id = ? AND status = ?", user.ID, "paid").First(&paid).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := server.settlePaidOrder(paid.OrderNo, "alipay", "release-test-payment", 198, "alipay_notify"); err != nil {
		t.Fatalf("duplicate notification of the same order failed: %v", err)
	}
	if err := db.First(&user, user.ID).Error; err != nil || user.Credits != 10 || user.TotalRecharged != 10 {
		t.Fatalf("unexpected balance %d / %d, err %v", user.Credits, user.TotalRecharged, err)
	}
}

func TestRecoveryRefundsInterruptedStandaloneJobsOnce(t *testing.T) {
	db := workflowTestDB(t)
	server := &Server{DB: db}
	user := models.User{Phone: "18000000091", Status: "active", Credits: 7, FrozenCredits: 16}
	saveReadinessFixture(t, db, &user)
	batch := models.CollectionBatch{OwnerUserID: user.ID, Status: "running", CreditsCharged: 10}
	job := models.StudioJob{OwnerUserID: user.ID, Status: "running", Tool: "image", CreditsCharged: 6}
	caption := models.StudioJob{OwnerUserID: user.ID, Status: "running", Tool: "clone_photo",
		CreditsCharged: 10, CreditsSettled: true, ResultCount: 2, ParamsJSON: `{"captionRetryPending":true}`}
	for _, row := range []any{&batch, &job, &caption} {
		saveReadinessFixture(t, db, row)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := server.recoverCollectionJobs(); err != nil {
			t.Fatal(err)
		}
		if err := server.recoverStudioJobs(); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []any{&batch, &job, &caption, &user} {
		if err := db.First(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if batch.Status != "failed" || job.Status != "failed" || caption.Status != "succeeded" || caption.ResultCount != 2 ||
		user.Credits != 23 || user.FrozenCredits != 0 {
		t.Fatalf("unexpected recovery: collection=%s studio=%s caption=%s/%d credits=%d frozen=%d",
			batch.Status, job.Status, caption.Status, caption.ResultCount, user.Credits, user.FrozenCredits)
	}
}

func TestSMSCodeUsesOnlyLatestRecordAndLimitsGuesses(t *testing.T) {
	db := workflowTestDB(t)
	if err := db.AutoMigrate(&models.SmsCode{}); err != nil {
		t.Fatal(err)
	}
	server := &Server{DB: db}
	const phone = "18000000092"
	for _, value := range []string{"234567", "345678"} {
		code := models.SmsCode{Phone: phone, Scene: "register", ExpiresAt: time.Now().Add(time.Minute),
			CodeHash: fmt.Sprintf("%x", sha256.Sum256([]byte(value)))}
		saveReadinessFixture(t, db, &code)
	}
	for attempt := 0; attempt < 5; attempt++ {
		valid, err := server.consumeCode(phone, "register", "234567")
		if err != nil {
			t.Fatal(err)
		}
		if valid {
			t.Fatal("previous code was accepted")
		}
	}
	valid, err := server.consumeCode(phone, "register", "345678")
	if err != nil {
		t.Fatal(err)
	}
	if valid {
		t.Fatal("latest code was accepted after five failed guesses")
	}
}

func saveReadinessFixture(t *testing.T, db *gorm.DB, row any) {
	t.Helper()
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
}
