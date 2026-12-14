package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"code-base-golang/internal/adapters/audio"
	"code-base-golang/internal/adapters/database"
	"code-base-golang/internal/adapters/discord"
	"code-base-golang/internal/adapters/embedding"
	"code-base-golang/internal/adapters/googlecalendar"
	"code-base-golang/internal/adapters/googledrive"
	"code-base-golang/internal/adapters/googlemeet"
	"code-base-golang/internal/adapters/llm"
	"code-base-golang/internal/adapters/msteams"
	"code-base-golang/internal/adapters/ocr"
	"code-base-golang/internal/adapters/rabbitmq"
	"code-base-golang/internal/adapters/redis"
	"code-base-golang/internal/adapters/s3"
	"code-base-golang/internal/adapters/smtp"
	"code-base-golang/internal/adapters/stt"
	"code-base-golang/internal/adapters/video"
	"code-base-golang/internal/adapters/youtube"
	"code-base-golang/internal/adapters/zoom"
	"code-base-golang/internal/config"
	"code-base-golang/internal/constants"
	"code-base-golang/internal/controllers"
	"code-base-golang/internal/pkg/migration"
	"code-base-golang/internal/repositories"
	"code-base-golang/internal/routes"
	"code-base-golang/internal/services"
	"code-base-golang/internal/workers"
)

func main() {
	// Load environment variables from .env if present
	config.LoadEnv()

	// Dispatch CLI migration commands if invoked as: go run cmd/api/main.go migrate <cmd>
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		cfg := config.Load()
		if err := migration.Run(cfg, os.Args[2:]); err != nil {
			log.Fatalf("migration failed: %v", err)
		}
		return
	}

	cfg := config.Load()

	// Initialize database adapter
	db, err := database.NewPostgres(cfg)
	if err != nil {
		if cfg.AppEnv == "production" {
			log.Fatalf("failed to connect to postgres: %v", err)
		}
		log.Printf("[WARN] postgres connection failed: %v", err)
	} else {
		log.Println("postgres adapter connected successfully")
		defer func() {
			if err := db.Close(); err != nil {
				log.Printf("error closing postgres connection: %v", err)
			}
		}()

		// Auto-run pending database migrations on startup if enabled via AUTO_MIGRATE=true
		if cfg.AutoMigrate {
			log.Println("running database auto-migration on startup...")
			if err := migration.Up(cfg, -1); err != nil {
				if cfg.AppEnv == "production" {
					log.Fatalf("database auto-migration failed: %v", err)
				}
				log.Printf("[WARN] database auto-migration failed: %v", err)
			} else {
				log.Println("database auto-migration finished successfully")
			}
		}
	}

	// Initialize redis adapter
	rdb, err := redis.New(cfg)
	if err != nil {
		if cfg.AppEnv == "production" {
			log.Fatalf("failed to connect to redis: %v", err)
		}
		log.Printf("[WARN] redis connection failed: %v", err)
	} else {
		log.Println("redis adapter connected successfully")
		defer func() {
			if err := rdb.Close(); err != nil {
				log.Printf("error closing redis connection: %v", err)
			}
		}()
	}

	// Initialize s3 storage adapter
	var storage services.FileStorage
	s3Adapter, err := s3.New(cfg)
	if err != nil {
		if cfg.AppEnv == "production" {
			log.Fatalf("failed to connect to s3: %v", err)
		}
		log.Printf("[WARN] s3 connection failed: %v", err)
	} else {
		storage = s3Adapter
		log.Println("s3 adapter connected successfully")
	}

	// Initialize rabbitmq adapter
	var broker *rabbitmq.RabbitMQ
	rmq, err := rabbitmq.New(cfg)
	if err != nil {
		if cfg.AppEnv == "production" {
			log.Fatalf("failed to connect to rabbitmq: %v", err)
		}
		log.Printf("[WARN] rabbitmq connection failed: %v", err)
	} else {
		broker = rmq
		log.Println("rabbitmq adapter connected successfully")
		defer func() {
			if err := rmq.Close(); err != nil {
				log.Printf("error closing rabbitmq connection: %v", err)
			}
		}()
	}

	// Initialize SMTP mailer adapter
	smtpAdapter := smtp.New(cfg)

	// Initialize AI & Media provider adapters
	sttAdapter := stt.NewOmniRoute(cfg)
	llmAdapter := llm.NewOmniRoute(cfg).WithVisionModel(cfg.LLMVisionModel)
	go func() {
		detectCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, res := range llmAdapter.DetectAllModelLimits(detectCtx) {
			if res.Err != nil {
				log.Printf("[LLM BOOT WARN] model limits detection failed for model=%s (using safe defaults until lazy refresh): %v", res.Model, res.Err)
				continue
			}
			log.Printf("[LLM BOOT] detected model=%s context_length=%d max_input_tokens=%d max_output_tokens=%d",
				res.Limits.Model, res.Limits.ContextLength, res.Limits.MaxInputTokens, res.Limits.MaxOutputTokens)
		}
	}()
	embeddingAdapter := embedding.NewOmniRoute(cfg)

	var audioExtractor services.AudioExtractor = audio.NewFFmpeg()
	if !audio.NewFFmpeg().IsAvailable() {
		log.Println("[INFO] ffmpeg binary not found in PATH, using fallback audio extractor")
		audioExtractor = audio.NewMock()
	}

	var visualExtractor services.VisualExtractor = video.NewFFmpegVisualExtractor()
	if !video.NewFFmpegVisualExtractor().IsAvailable() {
		log.Println("[INFO] ffmpeg binary not found in PATH, using fallback visual extractor")
		visualExtractor = video.NewMockVisualExtractor()
	}
	var localOCR services.LocalOCRExtractor = ocr.NewTesseractOCR()
	var visionAnalyzer services.VisionAnalyzer = llmAdapter

	ytExtractor, err := youtube.NewExtractorWithConfig(youtube.Config{
		ProxyURL: cfg.YouTubeProxyURL,
	})
	if err != nil {
		log.Printf("[WARN] Failed to initialize YouTube media extractor: %v", err)
	}

	gdriveExtractor := googledrive.NewExtractorWithConfig(googledrive.Config{
		AudioExtractor: audioExtractor,
	})

	var mediaExtractors []services.MediaLinkExtractor
	if ytExtractor != nil {
		mediaExtractors = append(mediaExtractors, ytExtractor)
	}
	if gdriveExtractor != nil {
		mediaExtractors = append(mediaExtractors, gdriveExtractor)
	}

	repo := repositories.New(db.DB(), rdb)
	var publisher services.EventPublisher
	if broker != nil {
		publisher = broker
	}
	// Initialize Meeting Voice Bot Adapters
	discordBotAdapter := discord.NewAdapter(discord.Config{
		Enabled:  cfg.MeetingBotEnabled || cfg.DiscordBotEnabled,
		BotToken: cfg.DiscordBotToken,
	})
	meetBotAdapter := googlemeet.NewAdapter(googlemeet.Config{
		Enabled:       cfg.MeetingBotEnabled || cfg.GoogleMeetBotEnabled,
		WebhookSecret: cfg.GoogleMeetBotWebhookSecret,
		Publisher:     publisher,
	})
	teamsBotAdapter := msteams.NewAdapter(msteams.Config{
		Enabled:       cfg.MeetingBotEnabled || cfg.MSTeamsBotEnabled,
		TenantID:      cfg.MSTeamsTenantID,
		ClientID:      cfg.MSTeamsClientID,
		ClientSecret:  cfg.MSTeamsClientSecret,
		WebhookSecret: cfg.MSTeamsBotWebhookSecret,
		CallbackURL:   cfg.MSTeamsCallbackURL,
		Publisher:     publisher,
	})
	zoomBotAdapter := zoom.NewAdapter(zoom.Config{
		Enabled:       cfg.MeetingBotEnabled || cfg.ZoomBotEnabled,
		WebhookSecret: cfg.ZoomBotWebhookSecret,
		ClientID:      cfg.ZoomClientID,
		ClientSecret:  cfg.ZoomClientSecret,
		AccountID:     cfg.ZoomAccountID,
		Publisher:     publisher,
	})

	googleCalendarAdapter := googlecalendar.NewAdapter(googlecalendar.Config{
		ClientID:     cfg.GoogleCalendarClientID,
		ClientSecret: cfg.GoogleCalendarClientSecret,
		RedirectURI:  cfg.GoogleCalendarRedirectURI,
	})

	svc := services.New(cfg, repo, storage, publisher).
		WithMailer(smtpAdapter).
		WithSTT(sttAdapter).
		WithLLM(llmAdapter).
		WithEmbedding(embeddingAdapter).
		WithAudioExtractor(audioExtractor).
		WithVisualExtractor(visualExtractor).
		WithVisionAnalyzer(visionAnalyzer).
		WithLocalOCR(localOCR).
		WithBotProvider(discordBotAdapter).
		WithBotProvider(meetBotAdapter).
		WithBotProvider(teamsBotAdapter).
		WithBotProvider(zoomBotAdapter).
		WithGoogleCalendarClient(googleCalendarAdapter)
	if len(mediaExtractors) > 0 {
		svc.WithMediaLinkExtractor(services.NewCompositeMediaLinkExtractor(mediaExtractors))
	}
	ctrls := controllers.New(cfg, svc)
	router := routes.NewRouter(cfg, ctrls, svc)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Register worker subscription to Message Queue and background cleanup scheduler
	var workerServer *workers.WorkerServer
	if broker != nil {
		workerServer = workers.New(cfg, svc, broker)
		workerServer.RegisterWorker()
		workerServer.StartCleanupTicker(ctx, 30*time.Minute)
		workerServer.StartCalendarDispatchTicker(ctx, 1*time.Minute)
		workerServer.StartCalendarSyncTicker(ctx, constants.DefaultCalendarSyncInterval)
	}

	httpServer := &http.Server{
		Addr:              ":" + cfg.HTTPPort,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("starting %s on port %s", cfg.AppName, cfg.HTTPPort)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server listen error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down server...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("server http shutdown error: %v", err)
	}

	if workerServer != nil {
		drainTimeout := cfg.WorkerShutdownTimeout
		if drainTimeout <= 0 {
			drainTimeout = 30 * time.Second
		}
		log.Printf("draining in-flight background worker jobs (timeout %v)...", drainTimeout)
		drainCtx, drainCancel := context.WithTimeout(context.Background(), drainTimeout)
		defer drainCancel()
		if err := workerServer.Shutdown(drainCtx); err != nil {
			log.Printf("worker drain encountered error or timeout: %v", err)
		} else {
			log.Println("all background workers drained cleanly")
		}
	}

	log.Println("server exited")
}
