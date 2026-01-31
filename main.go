package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"aasmodel/internal/config"
	"aasmodel/internal/keystore"
	"aasmodel/internal/proxy"
)

const defaultConfigPath = "config.json"
const version = "dev"

func main() {
	if err := run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 2 {
		printUsage()
		return errors.New("missing command")
	}

	switch args[1] {
	case "serve":
		return cmdServe(args[2:])
	case "init":
		return cmdInit(args[2:])
	case "key":
		return cmdKey(args[2:])
	case "version":
		fmt.Println("aasmodel", version)
		return nil
	case "-h", "--help", "help":
		printUsage()
		return nil
	default:
		printUsage()
		return fmt.Errorf("unknown command: %s", args[1])
	}
}

func printUsage() {
	fmt.Print(`aasmodel - OpenAI compatible model alias proxy

Usage:
  aasmodel init [--config config.json] [--keys keys.json]
  aasmodel serve [--config config.json]
  aasmodel key create --name NAME [--balance N] [--unlimited] [--keys keys.json]
  aasmodel key list [--keys keys.json]
  aasmodel key revoke --id ID [--keys keys.json]
  aasmodel key set-balance --id ID --balance N [--keys keys.json]
  aasmodel key topup --id ID --amount N [--keys keys.json]

Environment:
  Upstream keys are best provided via env vars referenced by config.
`)
}

func cmdServe(argv []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	configPath := fs.String("config", getenvDefault("AASMODEL_CONFIG", defaultConfigPath), "config path")
	if err := fs.Parse(argv); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel.SlogLevel()}))

	var ks *keystore.Store
	if cfg.RequireKey {
		var err error
		ks, err = keystore.NewFromFile(cfg.KeysFile)
		if err != nil {
			return err
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if ks != nil {
		d := cfg.KeysReloadInterval.AsDuration()
		if d > 0 {
			ks.StartAutoReload(ctx, d, logger)
		}
		if d := cfg.KeysAutosaveInterval.AsDuration(); d > 0 {
			ks.StartAutoSave(ctx, d, logger)
		}
	}

	srv := proxy.NewServer(cfg, ks, logger)
	return srv.ListenAndServe()
}

func cmdInit(argv []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	configPath := fs.String("config", defaultConfigPath, "config path")
	keysPath := fs.String("keys", "keys.json", "keys store path")
	force := fs.Bool("force", false, "overwrite existing files")
	if err := fs.Parse(argv); err != nil {
		return err
	}

	if !*force {
		if _, err := os.Stat(*configPath); err == nil {
			return fmt.Errorf("%s already exists (use --force)", *configPath)
		}
		if _, err := os.Stat(*keysPath); err == nil {
			return fmt.Errorf("%s already exists (use --force)", *keysPath)
		}
	}

	if err := os.MkdirAll(filepath.Dir(filepath.Clean(*configPath)), 0o755); err != nil && filepath.Dir(*configPath) != "." {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(*keysPath)), 0o755); err != nil && filepath.Dir(*keysPath) != "." {
		return err
	}

	cfg := config.Default(*keysPath)
	if err := config.Save(*configPath, cfg); err != nil {
		return err
	}
	if _, err := keystore.InitFile(*keysPath); err != nil {
		return err
	}
	fmt.Println("wrote", *configPath)
	fmt.Println("wrote", *keysPath)
	fmt.Println("next: edit config.json then run: aasmodel serve")
	return nil
}

func cmdKey(argv []string) error {
	if len(argv) < 1 {
		return errors.New("missing key subcommand")
	}
	switch argv[0] {
	case "create":
		return cmdKeyCreate(argv[1:])
	case "list":
		return cmdKeyList(argv[1:])
	case "revoke":
		return cmdKeyRevoke(argv[1:])
	case "set-balance":
		return cmdKeySetBalance(argv[1:])
	case "topup":
		return cmdKeyTopUp(argv[1:])
	default:
		return fmt.Errorf("unknown key subcommand: %s", argv[0])
	}
}

func cmdKeyCreate(argv []string) error {
	fs := flag.NewFlagSet("key create", flag.ContinueOnError)
	keysPath := fs.String("keys", "keys.json", "keys store path")
	name := fs.String("name", "", "key name")
	balance := fs.Int64("balance", 0, "initial balance (integer, in your own unit)")
	unlimited := fs.Bool("unlimited", false, "do not deduct balance")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *name == "" {
		return errors.New("--name is required")
	}

	ks, err := keystore.NewFromFile(*keysPath)
	if err != nil {
		return err
	}
	key, rec, err := ks.CreateKey(*name, time.Now(), *balance, *unlimited)
	if err != nil {
		return err
	}
	if err := ks.Save(*keysPath); err != nil {
		return err
	}

	fmt.Println("id:", rec.ID)
	fmt.Println("key:", key)
	fmt.Println("balance:", rec.Balance)
	fmt.Println("unlimited:", rec.Unlimited)
	return nil
}

func cmdKeyList(argv []string) error {
	fs := flag.NewFlagSet("key list", flag.ContinueOnError)
	keysPath := fs.String("keys", "keys.json", "keys store path")
	if err := fs.Parse(argv); err != nil {
		return err
	}

	ks, err := keystore.NewFromFile(*keysPath)
	if err != nil {
		return err
	}
	for _, rec := range ks.List() {
		fmt.Printf("%s\t%t\t%t\t%d\t%s\t%s\n", rec.ID, rec.Revoked, rec.Unlimited, rec.Balance, rec.CreatedAt.Format(time.RFC3339), rec.Name)
	}
	return nil
}

func cmdKeyRevoke(argv []string) error {
	fs := flag.NewFlagSet("key revoke", flag.ContinueOnError)
	keysPath := fs.String("keys", "keys.json", "keys store path")
	id := fs.String("id", "", "key id")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *id == "" {
		return errors.New("--id is required")
	}

	ks, err := keystore.NewFromFile(*keysPath)
	if err != nil {
		return err
	}
	if err := ks.Revoke(*id); err != nil {
		return err
	}
	if err := ks.Save(*keysPath); err != nil {
		return err
	}
	fmt.Println("revoked", *id)
	return nil
}

func cmdKeySetBalance(argv []string) error {
	fs := flag.NewFlagSet("key set-balance", flag.ContinueOnError)
	keysPath := fs.String("keys", "keys.json", "keys store path")
	id := fs.String("id", "", "key id")
	balance := fs.Int64("balance", 0, "new balance")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *id == "" {
		return errors.New("--id is required")
	}
	ks, err := keystore.NewFromFile(*keysPath)
	if err != nil {
		return err
	}
	if err := ks.SetBalance(*id, *balance); err != nil {
		return err
	}
	if err := ks.Save(*keysPath); err != nil {
		return err
	}
	fmt.Println("set balance", *id, "=>", *balance)
	return nil
}

func cmdKeyTopUp(argv []string) error {
	fs := flag.NewFlagSet("key topup", flag.ContinueOnError)
	keysPath := fs.String("keys", "keys.json", "keys store path")
	id := fs.String("id", "", "key id")
	amount := fs.Int64("amount", 0, "topup amount")
	if err := fs.Parse(argv); err != nil {
		return err
	}
	if *id == "" {
		return errors.New("--id is required")
	}
	if *amount < 0 {
		return errors.New("--amount must be >= 0")
	}
	ks, err := keystore.NewFromFile(*keysPath)
	if err != nil {
		return err
	}
	if err := ks.TopUp(*id, *amount); err != nil {
		return err
	}
	if err := ks.Save(*keysPath); err != nil {
		return err
	}
	fmt.Println("topup", *id, "+=", *amount)
	return nil
}

func getenvDefault(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
