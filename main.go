package main

import (
	"context"
	"embed"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
)

// Вшиваем HTML прямо в бинарник, чтобы не тащить папку templates в финальный Docker-образ
//
//go:embed templates/index.html
var templateFS embed.FS

type PageData struct {
	Env      string
	Hostname string
	Visits   string
}

func main() {
	port := getEnv("APP_PORT", "8080")
	appEnv := getEnv("APP_ENV", "local")
	redisAddr := getEnv("REDIS_ADDR", "")

	hostname, _ := os.Hostname()
	tmpl := template.Must(template.ParseFS(templateFS, "templates/index.html"))

	var rdb *redis.Client
	if redisAddr != "" {
		rdb = redis.NewClient(&redis.Options{Addr: redisAddr})
	}

	mux := http.NewServeMux()

	// Главная страница
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		visits := "Redis не подключен"
		if rdb != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			val, err := rdb.Incr(ctx, "page_visits").Result()
			if err != nil {
				visits = "Ошибка Redis: " + err.Error()
			} else {
				visits = strconv.FormatInt(val, 10)
			}
		}

		data := PageData{
			Env:      appEnv,
			Hostname: hostname,
			Visits:   visits,
		}
		tmpl.Execute(w, data)
	})

	// Healthcheck эндпоинт для Docker / Kubernetes
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if rdb != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 1*time.Second)
			defer cancel()
			if err := rdb.Ping(ctx).Err(); err != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte("UNHEALTHY: redis down"))
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	srv := &http.Server{
		Addr:    ":" + port,
		Handler: mux,
	}

	// Запуск сервера в горутине
	go func() {
		log.Printf("Сервер запущен на порту %s (env: %s)", port, appEnv)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Ошибка сервера: %v", err)
		}
	}()
	//test
	// Graceful Shutdown (важно для Docker stop!)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Получен сигнал завершения, плавно останавливаем сервер...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Принудительная остановка: %v", err)
	}
	log.Println("Сервер успешно остановлен")
}

func getEnv(key, fallback string) string {
	if val, ok := os.LookupEnv(key); ok {
		return val
	}
	return fallback
}
