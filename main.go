package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"logos/internal/api"
	"logos/internal/model"
	"logos/internal/update"
)

//go:embed all:frontend/src
var assets embed.FS

type cliFlags struct {
	headless    bool
	addr        string
	dataDir     string
	seedDemo    bool
	afterUpdate string
}

func parseFlags() cliFlags {
	var f cliFlags
	fs := flag.NewFlagSet("logos", flag.ContinueOnError)
	fs.BoolVar(&f.headless, "headless", false, "serve the UI and local API over HTTP instead of opening a desktop window")
	fs.StringVar(&f.addr, "addr", "127.0.0.1:9222", "listen address for --headless")
	fs.StringVar(&f.dataDir, "data", "", "data directory (default: ./data or <exe dir>/data)")
	fs.BoolVar(&f.seedDemo, "seed-demo", false, "seed demo data when the store is empty (preview only)")
	fs.StringVar(&f.afterUpdate, "after-update", "", "internal: PID of the previous process while restarting after an update")
	// Unknown args (e.g. macOS -psn_*) must not abort startup.
	_ = fs.Parse(os.Args[1:])
	if f.dataDir == "" {
		f.dataDir = defaultDataDir()
	}
	return f
}

func defaultDataDir() string {
	if v := strings.TrimSpace(os.Getenv("LOGOS_DATA")); v != "" {
		return v
	}
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		// Running under `go run` puts the binary in a temp dir; keep data in cwd.
		tmp := filepath.Clean(os.TempDir())
		if !strings.HasPrefix(strings.ToLower(dir), strings.ToLower(tmp)) {
			return filepath.Join(dir, "data")
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "data"
	}
	return filepath.Join(wd, "data")
}

// buildTag is overridden by release builds via -ldflags.
var buildTag = ""

func main() {
	f := parseFlags()
	version := model.Version
	if buildTag != "" {
		version = version + "+" + buildTag
	}

	// A restart launched by ApplyUpdate passes the old PID; give the previous
	// process a moment to release its listener before we bind ports.
	if f.afterUpdate != "" {
		time.Sleep(600 * time.Millisecond)
	}
	if exe, err := os.Executable(); err == nil {
		update.CleanupLeftovers(exe)
	}

	if f.headless {
		runHeadless(f, version)
		return
	}
	runDesktop(f, version)
}

func runHeadless(f cliFlags, version string) {
	core, err := api.NewCore(api.Options{
		DataDir:  f.dataDir,
		Mode:     "headless",
		Version:  version,
		SeedDemo: f.seedDemo,
	})
	if err != nil {
		log.Fatalf("logos: %v", err)
	}
	sub, err := fs.Sub(assets, "frontend/src")
	if err != nil {
		log.Fatalf("logos: embed frontend: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Printf("Logos %s (headless) -> http://%s  data=%s\n", version, f.addr, f.dataDir)
	if err := api.ServeHeadless(ctx, f.addr, sub, core); err != nil {
		log.Fatalf("logos: %v", err)
	}
}

func runDesktop(f cliFlags, version string) {
	core, err := api.NewCore(api.Options{
		DataDir:  f.dataDir,
		Mode:     "desktop",
		Version:  version,
		SeedDemo: f.seedDemo,
	})
	if err != nil {
		log.Fatalf("logos: %v", err)
	}

	err = wails.Run(&options.App{
		Title:            "Logos",
		Width:            1440,
		Height:           900,
		MinWidth:         1100,
		MinHeight:        700,
		Frameless:        true,
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 244, G: 241, B: 233, A: 1},
		OnStartup: func(ctx context.Context) {
			core.SetEmitter(func(evt model.Event) {
				wailsRuntime.EventsEmit(ctx, "logos:event", evt)
			})
			if err := core.Start(); err != nil {
				log.Printf("logos: start: %v", err)
			}
		},
		OnShutdown: func(ctx context.Context) {
			core.Shutdown()
		},
		Bind: []interface{}{core},
	})
	if err != nil {
		log.Printf("logos: %v", err)
	}
}
