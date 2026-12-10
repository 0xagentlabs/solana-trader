package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"solana-trader/internal/app"
	"solana-trader/internal/version"
	"solana-trader/internal/webui"
	"strconv"
	"time"

	"github.com/joho/godotenv"
	"golang.org/x/mod/semver"
)

func main() {
	showVersion := flag.Bool("version", false, "show build version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("signal-desk %s (commit %s, built %s)\n", version.Version, version.Commit, version.BuildDate)
		return
	}
	if err := loadEnv(); err != nil {
		log.Fatalf("load .env: %v", err)
	}
	if err := setupIfNeeded(os.Stdin, os.Stderr); err != nil {
		log.Fatal(err)
	}
	c := app.Config{AppID: app.Env("PRIVY_APP_ID"), AppSecret: app.Env("PRIVY_APP_SECRET"), VerificationKey: app.Env("PRIVY_VERIFICATION_KEY"), AuthorizationKey: app.Env("PRIVY_AUTHORIZATION_KEY"), SignerID: app.Env("PRIVY_SIGNER_ID"), PolicyID: app.Env("PRIVY_POLICY_ID"), JupiterKey: app.Env("JUPITER_API_KEY"), DBPath: app.Env("DATABASE_PATH"), MaxAmount: app.Env("MAX_INPUT_AMOUNT")}
	a, e := app.New(c)
	if e != nil {
		log.Fatal(e)
	}
	defer a.Close()
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	mux := http.NewServeMux()
	mux.Handle("/api/", a.Handler())
	webDir := os.Getenv("WEB_DIR")
	var frontend http.Handler
	if webDir != "" {
		frontend = http.FileServer(http.Dir(webDir))
	} else {
		frontend, e = webui.Handler()
		if e != nil {
			log.Fatal(e)
		}
		if frontend == nil {
			frontend = http.FileServer(http.Dir("web/dist"))
		}
	}
	mux.Handle("/", frontend)
	server := newHTTPServer(addr, mux)
	log.Printf("signal-desk %s (commit %s, built %s); listening on %s", version.Version, version.Commit, version.BuildDate, addr)
	go checkForUpdates()
	log.Fatal(server.ListenAndServe())
}

func loadEnv() error {
	err := godotenv.Load()
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return err
		}
		return errors.New("invalid dotenv format")
	}
	return nil
}

func checkForUpdates() {
	if setting := os.Getenv("CHECK_FOR_UPDATES"); setting != "" {
		enabled, err := strconv.ParseBool(setting)
		if err != nil {
			log.Printf("update check: invalid CHECK_FOR_UPDATES value; skipping")
			return
		}
		if !enabled {
			return
		}
	}
	repo := os.Getenv("UPDATE_REPOSITORY")
	if repo == "" {
		repo = version.Repository
	}
	if !semver.IsValid(version.Version) || repo == "" {
		log.Printf("update check skipped: release version or repository is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := version.Check(ctx, version.Client(), repo, version.Version, os.Getenv("UPDATE_GITHUB_TOKEN"))
	if err != nil {
		log.Printf("update check unavailable: %v", err)
		return
	}
	if result.Newer {
		log.Printf("new release available: %s (current %s): %s", result.Latest, result.Current, result.URL)
	} else {
		log.Printf("release check: current %s, latest %s", result.Current, result.Latest)
	}
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 60 * time.Second}
}
