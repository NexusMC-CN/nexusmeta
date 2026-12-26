// Package command provides the standalone generator, HTTP reader and exporter.
package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode"

	"nexusmc.local/nexusmeta/internal/catalog"
	"nexusmc.local/nexusmeta/internal/httpapi"
	"nexusmc.local/nexusmeta/internal/installation"
	"nexusmc.local/nexusmeta/internal/repository"
	"nexusmc.local/nexusmeta/internal/resource"
	"nexusmc.local/nexusmeta/internal/upstream"
)

var (
	ErrArguments = errors.New("invalid_arguments: use nexusmeta help")
	ErrSync      = errors.New("sync_failed: check status, source availability and writer.lock before retrying")
	ErrServe     = errors.New("serve_failed: check data directory and listen address")
	ErrExport    = errors.New("export_failed: use a new empty destination outside the data directory")
)

type App struct {
	Fetch   func(context.Context, upstream.Options) ([]catalog.Bundle, error)
	Listen  func(string, string) (net.Listener, error)
	Inspect func(context.Context, string) (resource.Report, error)
	Resolve func(context.Context, installation.Options) (installation.Plan, error)
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

const help = `NexusMeta: catalogs, resource reports and installation metadata

nexusmeta sync --data ./data [--partial] [--providers minecraft,fabric,quilt,forge,neoforge,bedrock-server,endstone,levilamina] [--game-version VERSION] [--timeout 2m]
nexusmeta serve --data ./data [--listen 127.0.0.1:4418]
nexusmeta export --data ./data --out ./public
nexusmeta inspect --input PATH [--publish --data ./data] [--timeout 2m]
nexusmeta resolve --game-version VERSION [--loader vanilla|fabric|quilt|forge|neoforge --loader-version VERSION] [--side client|server] [--os windows|linux|osx --arch x86|x86_64|arm64] [--installer PATH] [--publish --data ./data] [--timeout 2m]

Repeat --game-version (maximum 8) to request explicit Fabric/Quilt support evidence.
Bedrock providers are opt-in; default sync still selects the five Java providers.
sync generates immutable metadata; --partial explicitly refreshes each selected provider independently.
serve never contacts upstreams.
inspect/resolve print JSON by default; --publish includes it in HTTP/static snapshots.
No command executes resource entrypoints, installers, processors or games.
`

func (app *App) Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h")) {
		_, err := io.WriteString(out, help)
		return err
	}
	mode := args[0]
	if mode == "inspect" || mode == "resolve" {
		return app.runMetadata(ctx, mode, args[1:], out)
	}
	if mode != "sync" && mode != "serve" && mode != "export" {
		return ErrArguments
	}
	flags := flag.NewFlagSet(mode, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	data := flags.String("data", "./data", "private metadata directory")
	var providers, listen, destination string
	var games stringList
	var timeout time.Duration
	var partial bool
	switch mode {
	case "sync":
		flags.StringVar(&providers, "providers", "", "provider names")
		flags.Var(&games, "game-version", "explicit game version")
		flags.DurationVar(&timeout, "timeout", 2*time.Minute, "total sync budget")
		flags.BoolVar(&partial, "partial", false, "allow selected providers to refresh independently")
	case "serve":
		flags.StringVar(&listen, "listen", "127.0.0.1:4418", "HTTP listen address")
	case "export":
		flags.StringVar(&destination, "out", "", "new empty output directory")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(out, help)
			return err
		}
		return ErrArguments
	}
	if flags.NArg() != 0 || strings.TrimSpace(*data) == "" {
		return ErrArguments
	}
	options := upstream.Options{GameVersions: games}
	if mode == "sync" {
		if timeout < time.Second || timeout > 10*time.Minute || len(games) > 8 {
			return ErrArguments
		}
		if providers != "" {
			seen := map[string]bool{}
			for _, p := range strings.Split(providers, ",") {
				if seen[p] || !isProvider(p) {
					return ErrArguments
				}
				seen[p] = true
				options.Providers = append(options.Providers, p)
			}
		}
		seen := map[string]bool{}
		for _, g := range games {
			if len(g) == 0 || len(g) > 256 || strings.TrimSpace(g) != g || g == "." || g == ".." || strings.ContainsAny(g, "/\\") || strings.ContainsFunc(g, unicode.IsControl) || seen[g] {
				return ErrArguments
			}
			seen[g] = true
		}
	}
	if mode == "export" && strings.TrimSpace(destination) == "" {
		return ErrArguments
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := repository.Open(*data)
	if err != nil {
		return fmt.Errorf("data_unavailable: use a private writable directory; inspect abandoned locks only after stopping writers")
	}
	switch mode {
	case "sync":
		budget, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if partial {
			selected := options.Providers
			if len(selected) == 0 {
				selected = []string{"minecraft", "fabric", "quilt", "forge", "neoforge"}
			}
			var fetcher *upstream.Fetcher
			result, err := store.SynchronizePartial(budget, selected, func(c context.Context, provider string) (catalog.Bundle, error) {
				chosen := upstream.Options{Providers: []string{provider}, GameVersions: options.GameVersions}
				if app.Fetch != nil {
					bundles, err := app.Fetch(c, chosen)
					if err != nil {
						return catalog.Bundle{}, err
					}
					if len(bundles) != 1 || bundles[0].Catalog.Provider != provider {
						return catalog.Bundle{}, errors.New("invalid provider fetch result")
					}
					return bundles[0], nil
				}
				if fetcher == nil {
					sources, err := store.CurrentSources()
					if err != nil && !errors.Is(err, repository.ErrNotReady) {
						return catalog.Bundle{}, err
					}
					cache := make(map[string]catalog.Source, len(sources))
					for _, source := range sources {
						cache[source.URL] = source
					}
					fetcher = &upstream.Fetcher{Cache: cache}
				}
				bundles, err := fetcher.Fetch(c, chosen)
				if err != nil {
					return catalog.Bundle{}, err
				}
				if len(bundles) != 1 || bundles[0].Catalog.Provider != provider {
					return catalog.Bundle{}, errors.New("invalid provider fetch result")
				}
				return bundles[0], nil
			})
			if err != nil {
				return operationError(ErrSync, "sync", err)
			}
			return json.NewEncoder(out).Encode(result)
		}
		index, err := store.Synchronize(budget, func(c context.Context) ([]catalog.Bundle, error) {
			if app.Fetch != nil {
				return app.Fetch(c, options)
			}
			sources, err := store.CurrentSources()
			if err != nil && !errors.Is(err, repository.ErrNotReady) {
				return nil, err
			}
			cache := make(map[string]catalog.Source, len(sources))
			for _, source := range sources {
				cache[source.URL] = source
			}
			f := &upstream.Fetcher{Cache: cache}
			return f.Fetch(c, options)
		})
		if err != nil {
			return operationError(ErrSync, "sync", err)
		}
		return json.NewEncoder(out).Encode(index)
	case "export":
		if err := store.Export(ctx, destination); err != nil {
			return ErrExport
		}
		_, err := io.WriteString(out, "Metadata exported.\n")
		return err
	default:
		return app.serve(ctx, store, listen, out)
	}
}

func isProvider(p string) bool {
	switch p {
	case "minecraft", "fabric", "quilt", "forge", "neoforge", "bedrock-server", "endstone", "levilamina":
		return true
	}
	return false
}

func (app *App) serve(ctx context.Context, store *repository.Store, address string, out io.Writer) error {
	listen := app.Listen
	if listen == nil {
		listen = net.Listen
	}
	listener, err := listen("tcp", address)
	if err != nil {
		return ErrServe
	}
	handler := httpapi.New(store)
	// A fixed admission budget also bounds simultaneous file allocations. It is
	// independent of sync, which runs as a separate explicit CLI operation.
	slots := make(chan struct{}, 8)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			handler.ServeHTTP(w, r)
		default:
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "busy", http.StatusServiceUnavailable)
		}
	}), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	_, _ = io.WriteString(out, "NexusMeta HTTP reader started.\n")
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return ErrServe
		}
		return nil
	case <-ctx.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(deadline); err != nil {
			_ = server.Close()
			<-done
			return ErrServe
		}
		if err := <-done; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return ErrServe
		}
		return nil
	}
}
