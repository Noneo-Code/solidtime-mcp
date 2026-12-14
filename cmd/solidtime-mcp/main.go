// Command solidtime-mcp is an MCP server for the solidtime time tracker.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // user timezones on systems without a zoneinfo database

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Noneo-Code/solidtime-mcp/internal/mcpserver"
	"github.com/Noneo-Code/solidtime-mcp/internal/solidtime"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func init() {
	if version != "dev" {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = strings.TrimPrefix(info.Main.Version, "v")
	}
}

// minTokenLen is the shortest bearer token accepted for serve.
const minTokenLen = 16

const usage = `solidtime-mcp - MCP server for the solidtime time tracker

Usage:
  solidtime-mcp stdio [--read-only]           Run the MCP server over stdio
  solidtime-mcp serve [--read-only]           Run the MCP server over Streamable HTTP (bearer token)
                      [--addr 127.0.0.1:8767]
                      [--allow-remote]        Allow a non-loopback address (put it behind TLS)
  solidtime-mcp version

--read-only leaves out every tool that writes (timers, entries, projects...).

Environment variables:
  SOLIDTIME_API_TOKEN        solidtime API token (required; solidtime > Profile > API Tokens)
  SOLIDTIME_API_URL          instance or API URL (default https://app.solidtime.io/api)
  SOLIDTIME_ORGANIZATION_ID  organization to work in, when the account belongs to several
  SOLIDTIME_MCP_READ_ONLY    true: same as --read-only
  SOLIDTIME_MCP_TOKEN        bearer token HTTP clients must send to serve (at least 16 characters)
`

// errUsage marks command line mistakes (exit code 2).
var errUsage = errors.New("usage")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	err := dispatch(args, stdout, stderr)
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprint(stderr, usage)
		if msg := strings.TrimPrefix(err.Error(), errUsage.Error()); msg != "" {
			fmt.Fprintln(stderr, "solidtime-mcp:"+strings.TrimPrefix(msg, ":"))
		}
		return 2
	default:
		fmt.Fprintln(stderr, "solidtime-mcp:", err)
		return 1
	}
}

func dispatch(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, version)
		return nil
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return nil
	case "stdio":
		return runStdio(args[1:], stderr)
	case "serve":
		return runServe(args[1:], stderr)
	}
	return fmt.Errorf("%w: unknown command %q", errUsage, args[0])
}

// config is what both transports need.
type config struct {
	readOnly bool
	opts     mcpserver.Options
	api      *solidtime.API
}

func newFlags(name string, stderr io.Writer) (*flag.FlagSet, *bool) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	readOnly := fs.Bool("read-only", false, "leave out every tool that writes ($SOLIDTIME_MCP_READ_ONLY)")
	return fs, readOnly
}

// parse parses the flags; done is true when --help was asked.
func parse(fs *flag.FlagSet, args []string) (done bool, err error) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, nil
		}
		return false, fmt.Errorf("%w: %w", errUsage, err)
	}
	if fs.NArg() > 0 {
		return false, fmt.Errorf("%w: unexpected argument %q", errUsage, fs.Arg(0))
	}
	return false, nil
}

func loadConfig(readOnlyFlag bool) (config, error) {
	token := strings.TrimSpace(os.Getenv("SOLIDTIME_API_TOKEN"))
	if token == "" {
		return config{}, errors.New("$SOLIDTIME_API_TOKEN is required: create a token in solidtime > Profile > API Tokens")
	}
	readOnly := readOnlyFlag
	if v := strings.TrimSpace(os.Getenv("SOLIDTIME_MCP_READ_ONLY")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return config{}, fmt.Errorf("$SOLIDTIME_MCP_READ_ONLY: invalid boolean %q (use true or false)", v)
		}
		readOnly = readOnly || b
	}
	api := solidtime.New(os.Getenv("SOLIDTIME_API_URL"), token, "solidtime-mcp/"+version)
	return config{
		readOnly: readOnly,
		api:      api,
		opts: mcpserver.Options{
			OrganizationID: strings.TrimSpace(os.Getenv("SOLIDTIME_ORGANIZATION_ID")),
			ReadOnly:       readOnly,
			Version:        version,
		},
	}, nil
}

func newLogger(stderr io.Writer) *slog.Logger {
	return slog.New(slog.NewTextHandler(stderr, nil))
}

func runStdio(args []string, stderr io.Writer) error {
	fs, readOnly := newFlags("stdio", stderr)
	if done, err := parse(fs, args); done || err != nil {
		return err
	}
	cfg, err := loadConfig(*readOnly)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	newLogger(stderr).Info("serving MCP over stdio", "read_only", cfg.readOnly)
	srv := mcpserver.New(cfg.api, cfg.opts)
	if err := srv.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func runServe(args []string, stderr io.Writer) error {
	fs, readOnly := newFlags("serve", stderr)
	addr := fs.String("addr", "127.0.0.1:8767", "listen address")
	allowRemote := fs.Bool("allow-remote", false, "allow a non-loopback address (put it behind a TLS reverse proxy)")
	if done, err := parse(fs, args); done || err != nil {
		return err
	}
	if !*allowRemote && !mcpserver.IsLoopback(*addr) {
		return fmt.Errorf("refusing to listen on %s: it is reachable from other machines. Use 127.0.0.1, or pass --allow-remote behind TLS", *addr)
	}
	bearer := strings.TrimSpace(os.Getenv("SOLIDTIME_MCP_TOKEN"))
	if len(bearer) < minTokenLen {
		return fmt.Errorf("$SOLIDTIME_MCP_TOKEN must be set to a bearer token of at least %d characters (got %d), for example: openssl rand -hex 32", minTokenLen, len(bearer))
	}
	cfg, err := loadConfig(*readOnly)
	if err != nil {
		return err
	}
	log := newLogger(stderr)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := mcpserver.New(cfg.api, cfg.opts)
	httpSrv := &http.Server{Addr: *addr, Handler: mcpserver.HTTPHandler(srv, bearer, *allowRemote),
		ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	log.Info("serving MCP over HTTP", "url", "http://"+*addr+"/mcp", "read_only", cfg.readOnly)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
