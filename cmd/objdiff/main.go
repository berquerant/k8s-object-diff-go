package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/berquerant/k8s-object-diff-go/config"
	"github.com/berquerant/k8s-object-diff-go/version"
	"github.com/berquerant/structconfig"
	"github.com/spf13/pflag"
)

const (
	exitCodeDiffFound = 1
	exitCodeFailure   = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := pflag.NewFlagSet("main", pflag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		flagsUsage := strings.TrimRight(fs.FlagUsages(), "\n")
		_, _ = fmt.Fprintf(stdout, "%s\n```\n%s\n```\n", config.Usage(), flagsUsage)
	}

	fs.Bool("version", false, "print objdiff version")

	c, err := structconfig.NewConfigWithMerge(
		structconfig.New[config.Config](),
		structconfig.NewMerger[config.Config](),
		fs,
		structconfig.WithEnvPrefix("OBJDIFF_"),
		structconfig.WithArguments(args),
	)
	if errors.Is(err, pflag.ErrHelp) {
		return 0
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return exitCodeFailure
	}
	c.Stdin = stdin

	setupLogger(stderr, c.Debug, c.Quiet)

	if v, _ := fs.GetBool("version"); v {
		version.Write(stdout)
		return 0
	}
	if err := c.Validate(); err != nil {
		slog.Error("invalid config", slog.Any("err", err))
		return exitCodeFailure
	}

	if c.MCP {
		ctx, stop := signal.NotifyContext(
			context.Background(),
			syscall.SIGINT, syscall.SIGTERM,
		)
		err := c.RunMCP(ctx)
		stop()
		if err != nil {
			slog.Error("mcp server error", slog.Any("err", err))
			return exitCodeFailure
		}
		return 0
	}

	if fs.NArg() != 2 {
		slog.Error("2 files are required")
		return exitCodeFailure
	}
	if c.OutMode() == config.OutModeUnknown {
		slog.Error("invalid out", slog.String("out", c.Out))
		return exitCodeFailure
	}

	if err := c.Run(stdout, fs.Arg(0), fs.Arg(1)); err != nil {
		if errors.Is(err, config.ErrDiffFound) {
			if c.DiffSuccess {
				return 0
			}
			return exitCodeDiffFound
		}
		slog.Error("exit", slog.Any("err", err))
		return exitCodeFailure
	}
	return 0
}

func setupLogger(w io.Writer, debug, quiet bool) {
	level := slog.LevelInfo
	if debug {
		level = slog.LevelDebug
	}
	if quiet {
		level = slog.LevelError
	}
	handler := slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	})
	logger := slog.New(handler)
	slog.SetDefault(logger)
}
