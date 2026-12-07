package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
)

func TestDescribeAPIErrorExplainsDatabaseColumns(t *testing.T) {
	err := &mysql.MySQLError{Number: 1406, Message: "Data too long for column 'description' at row 1"}
	detail := describeAPIError(err)
	if !strings.Contains(detail, "description") || !strings.Contains(detail, "1406") {
		t.Fatalf("unexpected description: %s", detail)
	}
}

func TestDescribeAPIErrorRedactsSecrets(t *testing.T) {
	detail := describeAPIError(errors.New("request failed: api_key=sk-secret&token=abc"))
	if strings.Contains(detail, "sk-secret") || strings.Contains(detail, "token=abc") {
		t.Fatalf("secret leaked: %s", detail)
	}
	if !strings.Contains(detail, "api_key=***") {
		t.Fatalf("expected redacted marker: %s", detail)
	}
}

func TestDescribeAPIErrorExplainsTimeout(t *testing.T) {
	if detail := describeAPIError(context.DeadlineExceeded); !strings.Contains(detail, "超时") {
		t.Fatalf("unexpected timeout detail: %s", detail)
	}
}

func TestFailWithErrorReturnsCauseToFrontend(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/failure", func(c *gin.Context) {
		FailWithError(c, http.StatusInternalServerError, "用户列表加载失败",
			&mysql.MySQLError{Number: 1054, Message: "Unknown column 'nickname' in 'field list'"})
	})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/failure", nil))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", response.Code)
	}
	var payload struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if !strings.Contains(payload.Message, "用户列表加载失败") ||
		!strings.Contains(payload.Message, "nickname") ||
		!strings.Contains(payload.Message, "1054") {
		t.Fatalf("unexpected message: %s", payload.Message)
	}
}

func TestServerRecoveryReturnsJSONError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(ServerRecovery())
	router.GET("/panic", func(c *gin.Context) { panic("boom") })
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", response.Code)
	}
	var payload struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if payload.Code != 500 || !strings.Contains(payload.Message, "boom") {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}
