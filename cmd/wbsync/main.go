// Command wbsync pushes warehouse stock levels from stocks.csv to Wildberries.
//
//	wbsync          run forever: one pass per minute, status page on STATUS_ADDR
//	wbsync -once    run a single pass and exit (used for the "Проверка" step)
//	wbsync -marking           show which new tasks get which marking code (no writes)
//	wbsync -marking -marking-apply   create/use a supply, add tasks, attach codes
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"wbsync/internal/api"
	"wbsync/internal/config"
	"wbsync/internal/history"
	"wbsync/internal/marking"
	"wbsync/internal/status"
	"wbsync/internal/syncer"
	"wbsync/internal/wbclient"
)

func main() {
	once := flag.Bool("once", false, "run one pass and exit")
	markingMode := flag.Bool("marking", false, "attach Честный знак codes to new tasks and exit")
	markingApply := flag.Bool("marking-apply", false, "with -marking: really add tasks to a supply and attach codes")
	markingCodes := flag.String("marking-codes", "./exchange/коды_маркировки.txt", "file with marking codes, one per line")
	markingSupply := flag.String("marking-supply", "", "existing supply ID to add tasks to (default: create a new supply)")
	markingName := flag.String("marking-name", "Маркированные задания", "name of the supply created by -marking")
	envFile := flag.String("env", ".env", "path to .env file (optional)")
	flag.Parse()

	cfg, err := config.Load(*envFile)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	logger, closeLog, err := openLogger(cfg.LogFile)
	if err != nil {
		log.Fatalf("log: %v", err)
	}
	defer closeLog()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := wbclient.New(cfg.Token, cfg.ContentURL, cfg.MarketplaceURL, cfg.CommonURL, logger)
	client.Throttle(cfg.RequestsPerSecond)
	if err := client.Ping(ctx); err != nil {
		logger.Warn("WB ping failed, continuing", "error", err.Error())
	}

	if *markingMode {
		err := runMarking(ctx, client, *markingCodes, marking.Options{
			SupplyName: *markingName,
			SupplyID:   *markingSupply,
			Apply:      *markingApply,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "marking:", err)
			os.Exit(1)
		}
		return
	}

	hist, err := history.Open(cfg.HistoryFile)
	if err != nil {
		log.Fatalf("history: %v", err)
	}
	defer hist.Close()
	client.SetRecorder(hist)

	st := status.NewStore()
	sy := syncer.New(client, st, logger, syncer.Options{
		History:           hist,
		Warehouses:        cfg.Warehouses,
		ExchangeFile:      cfg.ExchangeFile,
		ExchangeMaxAge:    cfg.ExchangeMaxAge,
		Workers:           cfg.Workers,
		BatchSize:         cfg.BatchSize,
		RequestsPerSecond: cfg.RequestsPerSecond,
	}, nil)

	ctl := &controller{sy: sy, st: st}

	if *once {
		if err := sy.RunPass(ctx); err != nil {
			logger.Error("pass aborted", "error", err.Error())
			fmt.Fprintln(os.Stderr, "pass aborted:", err)
			os.Exit(1)
		}
		p := st.Snapshot()
		fmt.Printf("pass done: source=%s total=%d updated=%d failed=%d\n", p.Source, p.Total, p.Updated, len(p.Failed))
		for _, f := range p.Failed {
			fmt.Printf("  line %d  %s  %s\n", f.Line, f.Barcode, f.Reason)
		}
		return
	}

	trigger := make(chan struct{}, 1) // manual "run now" requests from the UI
	webDir := cfg.WebDir
	if _, err := os.Stat(webDir); err != nil {
		logger.Warn("web UI not found, serving API only", "dir", webDir)
		webDir = ""
	}
	srv := &http.Server{Addr: cfg.StatusAddr, Handler: api.Handler(api.Deps{
		Status:  st,
		History: hist,
		WebDir:  webDir,
		Trigger: func() bool {
			select {
			case trigger <- struct{}{}:
				return true
			default:
				return false
			}
		},
		Check:   client.CheckMarketplace,
		Control: ctl,
	}), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		logger.Info("status page listening", "addr", cfg.StatusAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("status server stopped", "error", err.Error())
		}
	}()
	defer srv.Shutdown(context.Background())

	for {
		if err := sy.RunPass(ctx); err != nil {
			logger.Info("shutting down", "reason", err.Error())
			return
		}
		// Start the next pass at the next minute boundary. Ticks missed during a
		// long pass are dropped, not queued.
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		st.SetNextRun(next)
		select {
		case <-time.After(time.Until(next)):
		case <-trigger:
		case <-ctx.Done():
			logger.Info("shutting down")
			return
		}
	}
}

// openLogger writes JSON log records to path, creating its directory if needed.
func openLogger(path string) (*slog.Logger, func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, nil, err
	}
	return slog.New(slog.NewJSONHandler(f, &slog.HandlerOptions{Level: slog.LevelInfo})), func() { f.Close() }, nil
}
