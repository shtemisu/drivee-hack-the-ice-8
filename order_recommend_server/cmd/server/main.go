package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"personal-ai-assistant/internal/controller/cli"
	"personal-ai-assistant/internal/controller/httpapi"
	wsapi "personal-ai-assistant/internal/controller/ws"
	"personal-ai-assistant/internal/infrastructure/artifacts"
	"personal-ai-assistant/internal/infrastructure/clock"
	"personal-ai-assistant/internal/infrastructure/csvsource"
	"personal-ai-assistant/internal/infrastructure/recorder"
	"personal-ai-assistant/internal/infrastructure/settings"
	logspeaker "personal-ai-assistant/internal/infrastructure/speaker"
	"personal-ai-assistant/internal/infrastructure/voiceclient"
	"personal-ai-assistant/internal/usecase"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dataDir := flag.String("data-dir", "", "directory with case CSV files")
	engineDir := flag.String("engine-dir", "", "directory with engine artifacts")
	shiftID := flag.Int("shift", 0, "shift_id to replay (CLI mode)")
	out := flag.String("out", "output/log.csv", "path to log.csv")
	limit := flag.Int("limit", 0, "max events to replay, 0 = all (CLI mode)")
	httpAddr := flag.String("http-addr", "", "start HTTP API on address, e.g. :8080")
	mode := flag.String("mode", "decision", "decision or speech (CLI mode)")
	voiceURL := flag.String("voice-url", os.Getenv("VOICE_URL"),
		"voice sidecar base URL; empty = LogSpeaker")
	flag.Parse()

	if *mode != "decision" && *mode != "speech" {
		return fmt.Errorf("--mode must be decision or speech")
	}

	dataPath := resolvePath(*dataDir, "data", "../data")
	enginePath := resolvePath(*engineDir, "data/processed/engine", "../data/processed/engine")

	model, err := artifacts.Load(enginePath)
	if err != nil {
		return fmt.Errorf("load engine artifacts: %w", err)
	}

	logRecorder, err := recorder.NewCSV(*out)
	if err != nil {
		return fmt.Errorf("create log: %w", err)
	}

	clockService := clock.New()

	// Один клиент к Python voice: /stt для команд и /tts для ответов.
	var voiceClient *voiceclient.Client
	if *voiceURL != "" {
		voiceClient = voiceclient.New(*voiceURL)
	}

	var sink usecase.PhraseSink
	var policy *usecase.Policy
	if *mode == "speech" {
		var speechEngine usecase.Speaker
		if voiceClient != nil {
			speechEngine = voiceclient.NewTTSSpeaker(voiceClient)
		} else {
			speechEngine = logspeaker.NewLog(800 * time.Millisecond)
		}
		policy = usecase.NewPolicy(speechEngine, logRecorder, clockService)
		sink = policy
	} else {
		sink = usecase.NewDirectSink(logRecorder, clockService)
	}

	// Memory, а не Static: команды водителя меняют настройки на лету.
	// Когда появится PostgreSQL, здесь будет settings.NewPostgres(...).
	settingsStore := settings.NewMemory()
	recommend := usecase.NewRecommend(model, settingsStore, sink)
	repository := csvsource.New(dataPath, model.NotificationTTL())
	replay := usecase.NewReplay(repository, recommend)

	if *httpAddr != "" {
		wsDeps := wsapi.Deps{
			Repository: repository,
			Model:      model,
			Settings:   settingsStore,
			Recorder:   logRecorder,
			Clock:      clockService,
		}
		// Не кладём typed nil в интерфейс: иначе Voice != nil,
		// и audio.command упадёт на nil-клиенте.
		if voiceClient != nil {
			wsDeps.Voice = voiceClient
		}

		wsController, err := wsapi.New(wsDeps)
		if err != nil {
			return err
		}

		mux := http.NewServeMux()
		mux.Handle("/ws", wsController)
		mux.Handle("/", httpapi.New(replay).Handler())
		return serveHTTP(*httpAddr, mux)
	}

	if *shiftID <= 0 {
		return fmt.Errorf("--shift is required in CLI mode")
	}

	ctx := context.Background()
	var waiter cli.Waiter
	if policy != nil {
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		go policy.Run(runCtx)
		ctx = runCtx
		waiter = policy
	}

	return cli.New(replay, os.Stdout, waiter).Run(ctx, *shiftID, *limit)
}

func serveHTTP(addr string, handler http.Handler) error {
	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errs := make(chan error, 1)
	go func() {
		errs <- server.ListenAndServe()
	}()

	select {
	case err := <-errs:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}

// resolvePath берёт явный флаг, иначе первый существующий путь из вариантов.
func resolvePath(flagValue string, candidates ...string) string {
	if flagValue != "" {
		return flagValue
	}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return ""
}
