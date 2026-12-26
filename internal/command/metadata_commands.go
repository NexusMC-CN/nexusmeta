package command

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"

	"nexusmc.local/nexusmeta/internal/installation"
	"nexusmc.local/nexusmeta/internal/repository"
	"nexusmc.local/nexusmeta/internal/resource"
)

var (
	ErrInspect = errors.New("inspect_failed: check input format, limits and diagnostics")
	ErrResolve = errors.New("resolve_failed: check the exact game/loader pair, installer and source availability")
	ErrPublish = errors.New("publish_failed: check snapshot capacity, data directory and writer.lock")
)

func (app *App) runMetadata(ctx context.Context, mode string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet(mode, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	data := flags.String("data", "./data", "private metadata directory")
	publish := flags.Bool("publish", false, "include the report in public HTTP/static snapshots")
	timeout := flags.Duration("timeout", 2*time.Minute, "total metadata budget")
	var input string
	var options installation.Options
	if mode == "inspect" {
		flags.StringVar(&input, "input", "", "local file or directory")
	} else {
		flags.StringVar(&options.GameVersion, "game-version", "", "exact Minecraft Java version")
		flags.StringVar(&options.Loader, "loader", "vanilla", "loader provider")
		flags.StringVar(&options.LoaderVersion, "loader-version", "", "exact loader version")
		flags.StringVar(&options.Side, "side", "client", "client or server")
		flags.StringVar(&options.OS, "os", defaultOS(), "target OS")
		flags.StringVar(&options.Arch, "arch", defaultArch(), "target architecture")
		flags.StringVar(&options.Installer, "installer", "", "local Forge/NeoForge installer archive")
	}
	if e := flags.Parse(args); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			_, e = io.WriteString(out, help)
			return e
		}
		return ErrArguments
	}
	if flags.NArg() != 0 || strings.TrimSpace(*data) == "" || *timeout < time.Second || *timeout > 10*time.Minute {
		return ErrArguments
	}
	if mode == "inspect" {
		if strings.TrimSpace(input) == "" {
			return ErrArguments
		}
	} else if !validInstallOptions(options) {
		return ErrArguments
	}
	if e := ctx.Err(); e != nil {
		return e
	}
	budget, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	var value any
	kind := "resources"
	if mode == "inspect" {
		inspect := app.Inspect
		if inspect == nil {
			inspect = resource.Inspect
		}
		report, e := inspect(budget, input)
		if e != nil {
			return ErrInspect
		}
		if *publish && (report.Status == "invalid" || report.Status == "unrecognized") {
			return ErrInspect
		}
		value = report
	} else {
		resolve := app.Resolve
		if resolve == nil {
			resolver := &installation.Resolver{}
			resolve = resolver.Resolve
		}
		plan, e := resolve(budget, options)
		if e != nil {
			return ErrResolve
		}
		kind = "installations"
		value = plan
	}
	if e := budget.Err(); e != nil {
		return e
	}
	if !*publish {
		return json.NewEncoder(out).Encode(value)
	}
	body, e := json.MarshalIndent(value, "", "  ")
	if e != nil {
		return publicationError("encode", e)
	}
	body = append(body, '\n')
	store, e := repository.Open(*data)
	if e != nil {
		return publicationError("open", e)
	}
	index, e := store.PublishDocuments(budget, []repository.Document{{Kind: kind, Body: body}}, time.Now().UTC())
	if e != nil {
		return publicationError("store", e)
	}
	return json.NewEncoder(out).Encode(index)
}

// Fixed stages and OS codes make local failures diagnosable without exposing
// filesystem paths or upstream content in CLI logs.
func publicationError(stage string, cause error) error {
	return operationError(ErrPublish, stage, cause)
}
func operationError(base error, stage string, cause error) error {
	var code syscall.Errno
	if errors.As(cause, &code) {
		return fmt.Errorf("%w: %s/os_%d", base, stage, uint64(code))
	}
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %s/cancelled", base, stage)
	}
	return fmt.Errorf("%w: %s/invalid_state", base, stage)
}
func validInstallOptions(o installation.Options) bool {
	if !metadataID(o.GameVersion) || (o.Side != "client" && o.Side != "server") || (o.OS != "windows" && o.OS != "linux" && o.OS != "osx") || (o.Arch != "x86" && o.Arch != "x86_64" && o.Arch != "arm64") {
		return false
	}
	switch o.Loader {
	case "vanilla":
		return o.LoaderVersion == "" && o.Installer == ""
	case "fabric", "quilt":
		return metadataID(o.LoaderVersion) && o.Installer == ""
	case "forge", "neoforge":
		return metadataID(o.LoaderVersion) && strings.TrimSpace(o.Installer) != ""
	}
	return false
}
func metadataID(v string) bool {
	return v != "" && len(v) <= 256 && strings.TrimSpace(v) == v && v != "." && v != ".." && !strings.ContainsAny(v, "/\\?#%") && !strings.ContainsFunc(v, unicode.IsControl)
}
func defaultOS() string {
	if runtime.GOOS == "darwin" {
		return "osx"
	}
	return runtime.GOOS
}
func defaultArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "386":
		return "x86"
	default:
		return runtime.GOARCH
	}
}
