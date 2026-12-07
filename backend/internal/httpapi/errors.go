package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"runtime/debug"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

var (
	errorSecretPattern = regexp.MustCompile(`(?i)(api[_-]?key|secret[_-]?key|access[_-]?key|token|authorization|password|x-amz-signature|ossaccesskeyid|signature)(\s*[:=]\s*|\s+)([^\s&,;]+)`)
	errorColumnPattern = regexp.MustCompile(`(?:column|for column|字段)\s*['"]([^'"]+)['"]`)
)

func describeAPIError(err error) string {
	if err == nil {
		return ""
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return describeMySQLError(mysqlErr)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "目标记录不存在"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "请求超时，外部服务未在限定时间内响应"
	}
	if errors.Is(err, context.Canceled) {
		return "请求已取消"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "网络请求超时，请检查供应商或存储服务连通性"
	}
	detail := redactErrorDetail(err.Error())
	if detail == "" {
		detail = fmt.Sprintf("%T", err)
	}
	return detail
}

func describeMySQLError(err *mysql.MySQLError) string {
	column := ""
	if match := errorColumnPattern.FindStringSubmatch(err.Message); len(match) > 1 {
		column = match[1]
	}
	switch err.Number {
	case 1045:
		return "数据库认证失败，请检查数据库账号和密码"
	case 1048:
		if column != "" {
			return fmt.Sprintf("数据库字段 %s 不能为空（MySQL 1048）", column)
		}
		return "数据库必填字段不能为空（MySQL 1048）"
	case 1049:
		return fmt.Sprintf("数据库不存在（MySQL 1049）：%s", redactErrorDetail(err.Message))
	case 1054:
		if column != "" {
			return fmt.Sprintf("数据库字段 %s 不存在（MySQL 1054），请确认已执行最新数据库迁移", column)
		}
		return fmt.Sprintf("数据库字段不存在（MySQL 1054）：%s", redactErrorDetail(err.Message))
	case 1062:
		return fmt.Sprintf("数据重复，违反唯一约束（MySQL 1062）：%s", redactErrorDetail(err.Message))
	case 1146:
		return fmt.Sprintf("数据表不存在（MySQL 1146）：%s，请执行最新数据库迁移", redactErrorDetail(err.Message))
	case 1364:
		return fmt.Sprintf("数据库字段缺少默认值（MySQL 1364）：%s", redactErrorDetail(err.Message))
	case 1366:
		return fmt.Sprintf("字符编码不兼容，写入失败（MySQL 1366）：%s", redactErrorDetail(err.Message))
	case 1406:
		if column != "" {
			return fmt.Sprintf("数据库字段 %s 写入内容超长（MySQL 1406）", column)
		}
		return fmt.Sprintf("数据库写入内容超长（MySQL 1406）：%s", redactErrorDetail(err.Message))
	case 1451:
		return fmt.Sprintf("存在关联数据，无法删除（MySQL 1451）：%s", redactErrorDetail(err.Message))
	case 1452:
		return fmt.Sprintf("关联记录不存在，无法保存（MySQL 1452）：%s", redactErrorDetail(err.Message))
	case 1690:
		return fmt.Sprintf("数值超出数据库范围（MySQL 1690）：%s", redactErrorDetail(err.Message))
	case 2003, 2005:
		return fmt.Sprintf("无法连接数据库（MySQL %d）：%s", err.Number, redactErrorDetail(err.Message))
	default:
		return fmt.Sprintf("数据库错误（MySQL %d）：%s", err.Number, redactErrorDetail(err.Message))
	}
}

func redactErrorDetail(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\r", " "))
	value = strings.ReplaceAll(value, "\n", " ")
	value = errorSecretPattern.ReplaceAllString(value, "$1=***")
	if utf8.RuneCountInString(value) > 600 {
		value = string([]rune(value)[:600]) + "…"
	}
	return value
}

func FailWithError(c *gin.Context, status int, message string, err error) {
	detail := describeAPIError(err)
	if detail == "" {
		Fail(c, status, message)
		return
	}
	log.Printf("api error: %s %s: %v", c.Request.Method, c.Request.URL.Path, err)
	if message == "" {
		Fail(c, status, detail)
		return
	}
	Fail(c, status, message+"："+detail)
}

func FailBind(c *gin.Context, err error, message string) {
	if err == nil {
		Fail(c, 400, message)
		return
	}
	FailWithError(c, 400, message, err)
}

func ServerRecovery() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			log.Printf("api panic: %s %s: %v\n%s", c.Request.Method, c.Request.URL.Path, recovered, debug.Stack())
			if !c.Writer.Written() {
				detail := redactErrorDetail(fmt.Sprint(recovered))
				Fail(c, 500, "服务器内部错误："+detail)
			}
			c.Abort()
		}()
		c.Next()
	}
}
