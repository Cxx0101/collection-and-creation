package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"sparkstudio/backend/internal/httpapi"
	"sparkstudio/backend/internal/models"
)

func main() {
	appEnv := env("APP_ENV", "development")
	if appEnv != "development" && appEnv != "production" {
		log.Fatal("APP_ENV must be development or production")
	}
	port := env("PORT", "8080")
	bind := ""
	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/")
	origins := splitList(os.Getenv("CORS_ORIGINS"))
	if appEnv == "production" {
		bind = "127.0.0.1"
		if err := validateEnvironment(appEnv, publicURL, origins); err != nil {
			log.Fatal(err)
		}
	}
	addr := net.JoinHostPort(env("BIND_ADDRESS", bind), port)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dsn := env("DB_DSN", "spark:password@tcp(127.0.0.1:3307)/sparkstudio?charset=utf8mb4&parseTime=True&loc=Local")
	dbLogger := logger.New(log.Default(), logger.Config{
		LogLevel: logger.Warn, SlowThreshold: 500 * time.Millisecond, ParameterizedQueries: true,
	})
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: dbLogger})
	if err != nil {
		log.Fatalf("connect mysql: %v", err)
	}
	pool, err := db.DB()
	if err != nil {
		log.Fatalf("get mysql connection pool: %v", err)
	}
	defer pool.Close()
	pool.SetMaxOpenConns(24)
	pool.SetMaxIdleConns(8)
	pool.SetConnMaxLifetime(30 * time.Minute)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	lock, err := lockProductionWorkers(ctx, pool, appEnv)
	if err != nil {
		log.Fatal(err)
	}
	defer lock.Close()
	go watchProductionLock(ctx, lock, stop)
	if err := db.AutoMigrate(
		&models.User{}, &models.SystemSetting{}, &models.SmsCode{},
		&models.CreditPackage{}, &models.PaymentOrder{}, &models.PaymentTrade{}, &models.CreditTransaction{},
		&models.ProviderConfig{}, &models.ProviderModel{}, &models.UserProviderConfig{},
		&models.StorageConfig{}, &models.TikhubConfig{},
		&models.Asset{}, &models.Product{}, &models.ProductImage{},
		&models.CollectionBatch{}, &models.CollectionItem{}, &models.CollectionKeyword{}, &models.StudioJob{},
		&models.Skill{}, &models.WechatAccount{}, &models.Workflow{}, &models.WorkflowRun{}, &models.CloneDraft{},
		&models.Inspiration{},
	); err != nil {
		log.Fatalf("migrate: %v", err)
	}

	uploadDir := env("UPLOAD_DIR", "./data/uploads")
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		log.Fatalf("create upload dir: %v", err)
	}
	if publicURL == "" {
		publicURL = "http://127.0.0.1:" + port
	}
	s := &httpapi.Server{
		DB:        db,
		UploadDir: uploadDir,
		PublicURL: publicURL,
	}
	if err := s.Seed(); err != nil {
		log.Fatalf("seed: %v", err)
	}
	if appEnv == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	r.Use(gin.LoggerWithFormatter(func(p gin.LogFormatterParams) string {
		path, _, _ := strings.Cut(p.Path, "?")
		return p.TimeStamp.Format(time.RFC3339) + " " + p.Method + " " + path + " " +
			http.StatusText(p.StatusCode) + " " + p.Latency.String() + "\n"
	}), httpapi.ServerRecovery())
	_ = r.SetTrustedProxies([]string{"127.0.0.1", "::1"})
	r.Use(cors.New(cors.Config{
		AllowOriginFunc: func(origin string) bool {
			for _, allowed := range origins {
				if origin == allowed {
					return true
				}
			}
			if appEnv != "production" {
				return strings.HasPrefix(origin, "http://localhost:") ||
					strings.HasPrefix(origin, "http://127.0.0.1:")
			}
			return false
		},
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Content-Length", "Content-Range", "Accept-Ranges"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))
	r.StaticFS("/uploads", gin.Dir(uploadDir, false))
	s.RegisterRoutes(r)

	waitForWorkers, err := s.StartWorkers(ctx)
	if err != nil {
		log.Fatalf("recover jobs: %v", err)
	}
	server := &http.Server{Addr: addr, Handler: r, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	serveErr := make(chan error, 1)
	log.Printf("SparkStudio API listening on %s", addr)
	go func() { serveErr <- server.Serve(listener) }()
	var fatalServeError error
	select {
	case <-ctx.Done():
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			fatalServeError = err
		}
		stop()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		log.Printf("shutdown HTTP server: %v", err)
	}
	if err := waitForWorkers(shutdownCtx); err != nil {
		log.Printf("shutdown workers: %v", err)
	}
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			fatalServeError = err
		}
	default:
	}
	if fatalServeError != nil {
		log.Fatalf("server: %v", fatalServeError)
	}
}

func validateEnvironment(appEnv, publicURL string, origins []string) error {
	if appEnv != "production" {
		return nil
	}
	jwt, encryption := os.Getenv("JWT_SECRET"), os.Getenv("DATA_ENCRYPTION_KEY")
	if !validProductionSecret(jwt) {
		return errors.New("production requires an independently generated JWT_SECRET of at least 32 characters")
	}
	if !validProductionSecret(encryption) || jwt == encryption {
		return errors.New("production requires a separate, independently generated DATA_ENCRYPTION_KEY of at least 32 characters")
	}
	if strings.TrimSpace(os.Getenv("DB_DSN")) == "" {
		return errors.New("production requires an explicit DB_DSN")
	}
	if !httpsOrigin(publicURL) {
		return errors.New("production requires an HTTPS PUBLIC_BASE_URL without a path")
	}
	for _, origin := range origins {
		if !httpsOrigin(origin) {
			return errors.New("production CORS_ORIGINS must contain HTTPS origins only")
		}
	}
	for variable, binary := range map[string]string{"FFMPEG_PATH": "ffmpeg", "FFPROBE_PATH": "ffprobe"} {
		if _, err := exec.LookPath(env(variable, binary)); err != nil {
			return fmt.Errorf("production requires %s on PATH or configured through %s: %w", binary, variable, err)
		}
	}
	return nil
}

func validProductionSecret(secret string) bool {
	lower := strings.ToLower(secret)
	return secret == strings.TrimSpace(secret) && len(secret) >= 32 &&
		!strings.Contains(lower, "change-me") && !strings.Contains(lower, "change-this") &&
		!strings.Contains(lower, "replace-me") && !strings.Contains(lower, "example") &&
		!strings.Contains(lower, "sparkstudio-local")
}

func httpsOrigin(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Hostname() != "" && parsed.User == nil &&
		parsed.Path == "" && parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == ""
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func splitList(value string) []string {
	parts := strings.Split(value, ",")
	items := make([]string, 0, len(parts))
	for _, part := range parts {
		if item := strings.TrimSpace(part); item != "" {
			items = append(items, item)
		}
	}
	return items
}
