package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

var (
	cmdSh       bool
	force       bool
	goCmd       bool
	parallelism int
	skips       []string
	unordered   bool
	verbose     bool
	without     bool
)

func parseFlags() error {
	flag.BoolVar(&cmdSh, "c", false, "command: command string execution with 'sh -c' prefix")
	flag.BoolVar(&force, "f", false, "force: continue execution even if dependencies failed")
	flag.BoolVar(&goCmd, "go", false, "go: execute with 'go' prefix")
	flag.IntVar(&parallelism, "p", runtime.GOMAXPROCS(0), "parallelism: max concurrent commands")
	//TODO -q (quiet)
	skip := flag.String("s", "", "skip: comma separated list of paths to skip")
	flag.BoolVar(&unordered, "u", false, "unordered: execute without waiting for dependencies")
	flag.BoolVar(&verbose, "v", false, "verbose: detailed logs")
	flag.BoolVar(&without, "w", false, "without: without 'go mod' prefix")
	flag.Parse()

	skips = nil
	for _, entry := range strings.Split(*skip, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		skips = append(skips, filepath.ToSlash(filepath.Clean(filepath.FromSlash(entry))))
	}
	if countBools(cmdSh, goCmd, without) > 1 {
		return errors.New("Invalid flags: only one of -c, -go, or -w may be used at a time")
	}
	if cmdSh && len(flag.Args()) > 1 {
		return errors.New("Invalid flags: -c accepts a single command string argument")
	}
	if parallelism < 1 {
		return errors.New("Invalid flags: -p must be at least 1")
	}
	return nil
}

func countBools(flags ...bool) (count int) {
	for _, f := range flags {
		if f {
			count++
		}
	}
	return count
}

func main() { os.Exit(Main()) }

func Main() (exitCode int) {
	if err := parseFlags(); err != nil {
		logln(err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	finished := make(chan struct{})
	sigDone := make(chan struct{})
	go func() {
		defer close(sigDone)
		select {
		case <-ctx.Done():
			logln("\nCancelling... interrupt again to exit")
			stop() // restore default exit behavior
		case <-finished:
		}
	}()

	err := newMods().run(ctx, flag.Args())
	close(finished)
	<-sigDone
	stop()
	if err != nil {
		logln("error:", err)
		return 1
	}
	return 0
}

func logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format, a...)
}

func logln(a ...any) {
	fmt.Fprintln(os.Stderr, a...)
}
