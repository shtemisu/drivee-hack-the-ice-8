package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"personal-ai-assistant/internal/controller/cli"
	"personal-ai-assistant/internal/controller/httpapi"
	wsapi "personal-ai-assistant/internal/controller/ws"
	"personal-ai-assistant/internal/infrastructure/artifacts"
	"personal-ai-assistant/internal/infrastructure/clock"
	"personal-ai-assistant/internal/infrastructure/csvsource"
	"personal-ai-assistant/internal/infrastructure/demand"
	"personal-ai-assistant/internal/infrastructure/recorder"
	"personal-ai-assistant/internal/infrastructure/settings"
	"personal-ai-assistant/internal/infrastructure/simsource"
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
	simulationsDir := flag.String("simulations-dir", "",
		"directory with exported ShiftSimulation JSON")
	flag.Parse()

	if *mode != "decision" && *mode != "speech" {
		return fmt.Errorf("--mode must be decision or speech")
	}

	dataPath := resolvePath(*dataDir, "data", "../data")
	enginePath := resolvePath(*engineDir, "data/processed/engine", "../data/processed/engine")
	simulationsPath := resolvePath(*simulationsDir,
		"web/public/simulations", "../web/public/simulations")

	model, err := artifacts.Load(enginePath)
	if err != nil {
		return fmt.Errorf("load engine artifacts: %w", err)
	}

	// Советник по спросу необязателен: без zone_demand.csv работают
	// рекомендации и команды, просто нет подсказок «куда ехать».
	advisor, err := demand.Load(dataPath)
	if err != nil {
		log.Printf("demand advisor disabled: %v", err)
		advisor = nil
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

	// Для HTTP/WS-демо читаем уже выгруженный JSON смены: не нужно
	// каждый раз сканировать 3+ ГБ feed_snapshots.csv.
	var repository usecase.ShiftRepository
	if *httpAddr != "" && simulationsReady(simulationsPath) {
		repository = simsource.New(simulationsPath)
	} else {
		repository = csvsource.New(dataPath, model.NotificationTTL())
	}
	replay := usecase.NewReplay(repository, recommend)

	if *httpAddr != "" {
		wsDeps := wsapi.Deps{
			Repository: repository,
			Model:      model,
			Settings:   settingsStore,
			Recorder:   logRecorder,
			Clock:      clockService,
		}
		if advisor != nil {
			wsDeps.Advisor = advisor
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

		// CSV-фолбэк: первая загрузка смены сканирует несколько файлов.
		// Прогреваем её в фоне, чтобы первый session.start не ждал.
		if csvRepo, ok := repository.(*csvsource.Repository); ok {
			go prewarmSimulations(csvRepo, simulationsPath)
		}

		mux := http.NewServeMux()
		mux.Handle("/ws", wsController)
		httpController := httpapi.New(replay, simulationsPath, *out)
		httpController.SetLogReset(logRecorder.Reset)
		mux.Handle("/", httpController.Handler())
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

// prewarmSimulations прогревает кэш смен из web/public/simulations/index.json.
// Ошибки не фатальны: сессия загрузит смену сама.
func prewarmSimulations(repo *csvsource.Repository, dir string) {
	raw, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return
	}

	var summaries []struct {
		ShiftID int `json:"shiftId"`
	}
	if err := json.Unmarshal(raw, &summaries); err != nil {
		return
	}

	for _, summary := range summaries {
		if summary.ShiftID <= 0 {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, loadErr := repo.LoadShift(ctx, summary.ShiftID)
		cancel()
		if loadErr != nil {
			log.Printf("prewarm shift %d: %v", summary.ShiftID, loadErr)
			continue
		}
		log.Printf("prewarm shift %d: ready", summary.ShiftID)
	}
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

func simulationsReady(dir string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "index.json"))
	return err == nil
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
