package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/Jaikin-SASU/murmuration/internal/agent"
	"github.com/Jaikin-SASU/murmuration/pkg/backend"
	"github.com/Jaikin-SASU/murmuration/pkg/capability"
)

type agentConfig struct {
	serverURL     string
	ollamaURL     string
	advertiseURL  string
	listenAddr    string
	token         string
	nodeID        string
	hostname      string
	autoPresence  bool
	presence      capability.PresenceState
	interval      time.Duration
	gpuVendor     capability.GPUVendor
	gpuVRAMMB     int64
	gpuFreeVRAMMB int64
	manualGPU     bool
}

func parseAgentConfig(args []string, stderr io.Writer) (agentConfig, error) {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}

	var cfg agentConfig
	var presenceRaw, gpuVendorRaw string
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.serverURL, "server", "", "URL du control plane (requis)")
	fs.StringVar(&cfg.ollamaURL, "ollama", "http://127.0.0.1:11434", "URL Ollama locale")
	fs.StringVar(&cfg.listenAddr, "listen", ":11435", "adresse d'écoute du proxy d'inférence agent")
	fs.StringVar(&cfg.advertiseURL, "advertise-url", "", "URL du proxy joignable par le serveur (défaut: détection auto)")
	fs.StringVar(&cfg.token, "token", "", "Bearer token partagé avec le serveur")
	fs.StringVar(&cfg.nodeID, "node-id", "", "identifiant stable du node (défaut: hostname)")
	fs.StringVar(&cfg.hostname, "hostname", hostname, "nom du poste publié")
	fs.StringVar(&presenceRaw, "presence", string(capability.PresenceActive), "présence: active, idle, free ou auto")
	fs.DurationVar(&cfg.interval, "interval", 3*time.Second, "intervalle entre heartbeats")
	fs.StringVar(&gpuVendorRaw, "gpu-vendor", "", "override GPU: nvidia, amd ou apple")
	fs.Int64Var(&cfg.gpuVRAMMB, "gpu-vram-mb", 0, "override VRAM GPU totale en Mio")
	fs.Int64Var(&cfg.gpuFreeVRAMMB, "gpu-free-vram-mb", 0, "override VRAM GPU libre en Mio (défaut: totale)")
	if err := fs.Parse(args); err != nil {
		return agentConfig{}, err
	}
	if fs.NArg() != 0 {
		return agentConfig{}, fmt.Errorf("arguments inattendus: %s", strings.Join(fs.Args(), " "))
	}

	cfg.serverURL = strings.TrimRight(strings.TrimSpace(cfg.serverURL), "/")
	if cfg.serverURL == "" {
		return agentConfig{}, errors.New("--server est requis")
	}
	if err := validateHTTPURL("--server", cfg.serverURL); err != nil {
		return agentConfig{}, err
	}
	cfg.ollamaURL = strings.TrimRight(strings.TrimSpace(cfg.ollamaURL), "/")
	if err := validateHTTPURL("--ollama", cfg.ollamaURL); err != nil {
		return agentConfig{}, err
	}
	if cfg.listenAddr = strings.TrimSpace(cfg.listenAddr); cfg.listenAddr == "" {
		return agentConfig{}, errors.New("--listen ne peut pas être vide")
	}
	if cfg.advertiseURL != "" {
		cfg.advertiseURL = strings.TrimRight(strings.TrimSpace(cfg.advertiseURL), "/")
		if err := validateHTTPURL("--advertise-url", cfg.advertiseURL); err != nil {
			return agentConfig{}, err
		}
	}
	if cfg.hostname == "" {
		return agentConfig{}, errors.New("--hostname ne peut pas être vide")
	}
	if cfg.nodeID == "" {
		cfg.nodeID = cfg.hostname
	}
	if cfg.interval <= 0 {
		return agentConfig{}, errors.New("--interval doit être positif")
	}

	switch capability.PresenceState(presenceRaw) {
	case "auto":
		if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
			return agentConfig{}, errors.New("--presence auto exige macOS ou Windows")
		}
		cfg.autoPresence = true
		cfg.presence = capability.PresenceActive
	case capability.PresenceActive, capability.PresenceIdle, capability.PresenceFree:
		cfg.presence = capability.PresenceState(presenceRaw)
	default:
		return agentConfig{}, fmt.Errorf("--presence invalide %q (attendu: active, idle, free ou auto)", presenceRaw)
	}

	cfg.manualGPU = gpuVendorRaw != "" || cfg.gpuVRAMMB != 0 || cfg.gpuFreeVRAMMB != 0
	if cfg.manualGPU {
		switch capability.GPUVendor(gpuVendorRaw) {
		case capability.VendorNVIDIA, capability.VendorAMD, capability.VendorApple:
			cfg.gpuVendor = capability.GPUVendor(gpuVendorRaw)
		default:
			return agentConfig{}, fmt.Errorf("--gpu-vendor invalide %q (attendu: nvidia, amd ou apple)", gpuVendorRaw)
		}
		if cfg.gpuVRAMMB <= 0 {
			return agentConfig{}, errors.New("--gpu-vram-mb doit être positif avec un override GPU")
		}
		if cfg.gpuFreeVRAMMB == 0 {
			cfg.gpuFreeVRAMMB = cfg.gpuVRAMMB
		}
		if cfg.gpuFreeVRAMMB < 0 || cfg.gpuFreeVRAMMB > cfg.gpuVRAMMB {
			return agentConfig{}, errors.New("--gpu-free-vram-mb doit être compris entre 0 et --gpu-vram-mb")
		}
	}

	return cfg, nil
}

func validateHTTPURL(flagName, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s doit être une URL HTTP(S) valide", flagName)
	}
	return nil
}

func runAgent(ctx context.Context, cfg agentConfig, stdout io.Writer) error {
	localOllama := backend.NewOllama(cfg.ollamaURL)
	target, err := url.Parse(cfg.ollamaURL)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", cfg.listenAddr)
	if err != nil {
		return fmt.Errorf("écoute du proxy agent sur %s: %w", cfg.listenAddr, err)
	}
	defer listener.Close()

	advertiseURL, err := resolveAdvertiseURL(cfg.advertiseURL, cfg.serverURL, listener.Addr())
	if err != nil {
		return err
	}
	proxyServer := &http.Server{
		Handler:           newInferenceHandler(target, cfg.token),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	base := capability.Node{
		ID:       cfg.nodeID,
		Hostname: cfg.hostname,
		Caps: capability.Capabilities{
			OS:        capability.OS(runtime.GOOS),
			CPUCores:  runtime.NumCPU(),
			Backends:  []string{"ollama"},
			Endpoints: map[string]string{"ollama": advertiseURL},
		},
	}
	if cfg.manualGPU {
		base.Caps.GPUs = []capability.GPUInfo{{
			Vendor:      cfg.gpuVendor,
			VRAMTotalMB: cfg.gpuVRAMMB,
			VRAMFreeMB:  cfg.gpuFreeVRAMMB,
		}}
	} else {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		base.Caps.GPUs = agent.DetectGPUs(probeCtx, nil)
		cancel()
	}

	a := agent.New(cfg.serverURL, base)
	a.Token = cfg.token
	a.Interval = cfg.interval
	a.Detector = agent.StaticDetector{State: cfg.presence}
	if cfg.autoPresence {
		a.Detector = agent.IdleBased{ActiveThreshold: 5 * time.Minute, IdleInput: agent.InputIdle}
	}
	a.LoadedModels = func(parent context.Context) []string {
		probeCtx, cancel := context.WithTimeout(parent, 3*time.Second)
		defer cancel()
		models, err := localOllama.ListModels(probeCtx)
		if err != nil {
			return nil
		}
		return models
	}
	if !cfg.manualGPU {
		a.GPUProbe = func(parent context.Context) []capability.GPUInfo {
			probeCtx, cancel := context.WithTimeout(parent, 3*time.Second)
			defer cancel()
			return agent.DetectGPUs(probeCtx, nil)
		}
	}

	if cfg.token == "" {
		fmt.Fprintln(stdout, "attention: plan de contrôle et proxy agent sans authentification")
	}
	fmt.Fprintf(stdout, "agent %s (%s) → %s, inférence=%s, présence=%s\n", cfg.nodeID, cfg.hostname, cfg.serverURL, advertiseURL, cfg.presence)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	proxyErrCh := make(chan error, 1)
	agentErrCh := make(chan error, 1)
	go func() { proxyErrCh <- proxyServer.Serve(listener) }()
	go func() {
		agentErrCh <- a.Run(runCtx, func(err error) {
			fmt.Fprintf(stdout, "heartbeat échoué: %v\n", err)
		})
	}()

	var runErr error
	select {
	case <-ctx.Done():
	case err := <-proxyErrCh:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("proxy d'inférence: %w", err)
		}
	case err := <-agentErrCh:
		if !errors.Is(err, context.Canceled) && !(errors.Is(err, context.DeadlineExceeded) && runCtx.Err() != nil) {
			runErr = err
		}
	}

	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := proxyServer.Shutdown(shutdownCtx); err != nil && runErr == nil {
		return fmt.Errorf("arrêt du proxy agent: %w", err)
	}
	return runErr
}
