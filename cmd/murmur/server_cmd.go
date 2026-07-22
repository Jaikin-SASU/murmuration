package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Jaikin-SASU/murmuration/internal/server"
	"github.com/Jaikin-SASU/murmuration/internal/version"
	"github.com/Jaikin-SASU/murmuration/pkg/backend"
	"github.com/Jaikin-SASU/murmuration/pkg/capability"
)

type serverConfig struct {
	addr  string
	token string
}

func parseServerConfig(args []string, stderr io.Writer) (serverConfig, error) {
	var cfg serverConfig
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.addr, "addr", ":8080", "adresse d'écoute HTTP")
	fs.StringVar(&cfg.token, "token", "", "Bearer token de l'API publique (vide = sans auth)")
	if err := fs.Parse(args); err != nil {
		return serverConfig{}, err
	}
	if fs.NArg() != 0 {
		return serverConfig{}, fmt.Errorf("arguments inattendus: %s", strings.Join(fs.Args(), " "))
	}
	if strings.TrimSpace(cfg.addr) == "" {
		return serverConfig{}, errors.New("--addr ne peut pas être vide")
	}
	return cfg, nil
}

func runServer(ctx context.Context, cfg serverConfig, stdout io.Writer) error {
	var auth server.Authenticator = server.AllowAll{}
	if cfg.token != "" {
		auth = server.StaticToken{Token: cfg.token}
	} else {
		fmt.Fprintln(stdout, "attention: API publique sans authentification (utilisez --token en production)")
	}

	controlPlane := server.New(server.Options{
		Auth: auth,
		Factory: func(n capability.Node, backendName string) (backend.Backend, error) {
			be, err := server.DefaultBackendFactory(n, backendName)
			if err != nil {
				return nil, err
			}
			if ollama, ok := be.(*backend.Ollama); ok {
				ollama.WithBearerToken(cfg.token)
			}
			return be, nil
		},
	})
	httpServer := &http.Server{
		Addr:              cfg.addr,
		Handler:           controlPlane.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	errCh := make(chan error, 1)
	go func() {
		fmt.Fprintf(stdout, "control plane en écoute sur %s (version %s)\n", cfg.addr, version.Version)
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("arrêt du serveur: %w", err)
		}
		return nil
	}
}
