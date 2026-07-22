package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/Jaikin-SASU/murmuration/internal/version"
)

const commandName = "murmur"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", commandName, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		writeUsage(stderr)
		return errors.New("commande requise")
	}

	switch args[0] {
	case "server":
		cfg, err := parseServerConfig(args[1:], stderr)
		if err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return runServer(ctx, cfg, stdout)
	case "agent":
		cfg, err := parseAgentConfig(args[1:], stderr)
		if err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		return runAgent(ctx, cfg, stdout)
	case "version", "--version", "-version":
		fmt.Fprintln(stdout, version.Version)
		return nil
	case "help", "--help", "-h":
		writeUsage(stdout)
		return nil
	default:
		writeUsage(stderr)
		return fmt.Errorf("commande inconnue %q", args[0])
	}
}

func writeUsage(w io.Writer) {
	fmt.Fprintln(w, `Murmuration — pool de calcul LLM distribué

Usage:
  murmur server [options]   lance le control plane et l'API OpenAI
  murmur agent [options]    enrôle ce poste et publie sa télémétrie
  murmur version            affiche la version

Utilisez "murmur <commande> --help" pour les options d'une commande.`)
}
