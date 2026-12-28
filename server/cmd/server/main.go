package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ShanWuYinShe/persona_ar/server/internal/api"
	"github.com/ShanWuYinShe/persona_ar/server/internal/bootstrap"
	"github.com/ShanWuYinShe/persona_ar/server/internal/config"
)

func main() {
	cfg := config.Settings
	storageCtx, cancelStorage := context.WithTimeout(context.Background(), 30*time.Second)
	storage, err := bootstrap.ConfigureStorage(storageCtx)
	cancelStorage()
	if err != nil {
		log.Fatalf("存储初始化失败: %v", err)
	}
	defer storage.Close()
	log.Printf("存储后端: %s", storage.Backend())

	sharedCtx, cancelShared := context.WithTimeout(context.Background(), 15*time.Second)
	sharedState, err := bootstrap.ConfigureSharedState(sharedCtx)
	cancelShared()
	if err != nil {
		storage.Close()
		log.Fatalf("共享状态初始化失败: %v", err)
	}
	defer sharedState.Close()
	log.Printf("共享状态后端: %s", sharedState.Backend())

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	// 可信代理：只信环境变量声明的反代（默认仅本机回环），否则 X-Forwarded-For 可被伪造绕过 IP 限流。
	if err := r.SetTrustedProxies(api.TrustedProxiesFromEnv()); err != nil {
		log.Printf("可信代理配置无效，回退为不信任任何代理: %v", err)
		_ = r.SetTrustedProxies(nil)
	}
	r.Use(gin.Recovery())
	r.Use(gin.Logger())

	// 跨域支持 (CORS)
	r.Use(func(c *gin.Context) {
		c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, DELETE")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}
		c.Next()
	})

	api.RegisterRoutes(r)

	addr := fmt.Sprintf("%s:%s", cfg.Host, cfg.Port)
	srv := &http.Server{
		Addr:    addr,
		Handler: r,
	}

	go func() {
		log.Printf("🚀 [Persona AR Brain] Go server starting on http://%s", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server startup failed: %v", err)
		}
	}()

	// 优雅停机信号捕获
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down server gracefully...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced shutdown: %v", err)
	}

	log.Println("Server exiting complete.")
}
