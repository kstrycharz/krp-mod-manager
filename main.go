package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os/exec"
	"runtime"

	"krp-content-manager/internal/config"
	"krp-content-manager/internal/modstore"
	"krp-content-manager/internal/server"
)

//go:embed frontend/*
var frontendFS embed.FS

func main() {
	port := flag.Int("port", 9420, "HTTP server port")
	noBrowser := flag.Bool("no-browser", false, "Don't auto-open browser")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Sub-filesystem to serve frontend/ contents at root
	frontend, err := fs.Sub(frontendFS, "frontend")
	if err != nil {
		log.Fatalf("Failed to create frontend FS: %v", err)
	}

	store, err := modstore.Load()
	if err != nil {
		log.Fatalf("Failed to load mod store: %v", err)
	}

	srv := server.New(cfg, store, frontend)

	addr := fmt.Sprintf(":%d", *port)
	url := fmt.Sprintf("http://localhost:%d", *port)

	if !*noBrowser {
		go openBrowser(url)
	}

	log.Fatal(srv.ListenAndServe(addr))
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Run()
}
