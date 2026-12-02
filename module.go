package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/mod/modfile"
)

type depWait struct {
	dep  Dep
	done <-chan struct{}
}

type module struct {
	Dep

	rawDeps []Dep
	waits   []depWait

	logs bytes.Buffer
}

type result struct {
	Dep

	logs bytes.Buffer

	skipped bool
	*command

	err error
}
type command struct {
	name string
	//TODO separate err/out?
	output bytes.Buffer
}

func (m *module) newResult(err error) *result {
	return &result{Dep: m.Dep, logs: m.logs, err: err}
}

func (m *module) logf(format string, a ...any) {
	fmt.Fprintf(&m.logs, format, a...)
}

// listRelative populates m.mod and m.rawDeps.
func (m *module) listRelative(wd string) error {
	mf, err := modFile(string(m.rel))
	if err != nil {
		return err
	}
	if mf.Module != nil {
		m.mod = ModulePath(mf.Module.Mod.Path)
		if verbose {
			m.logf("%s/go.mod: module %s\n", m.rel, m.mod)
		}
	}
	for _, l := range mf.Replace {
		if modfile.IsDirectoryPath(l.New.Path) {
			var rel string
			if filepath.IsAbs(l.New.Path) && wd != "" {
				if r, err := filepath.Rel(wd, l.New.Path); err == nil {
					rel = r
				} else {
					rel = l.New.Path
				}
			} else {
				rel = filepath.Join(string(m.rel), l.New.Path)
			}
			m.rawDeps = append(m.rawDeps, Dep{
				rel: RelativePath(rel),
				mod: ModulePath(l.Old.Path),
			})
		}
	}
	return nil
}

// ensureDones verifies local dependency go.mod files exist and records depWait entries in m.waits.
func (m *module) ensureDones(dones map[RelativePath]chan struct{}) error {
	for _, dep := range m.rawDeps {
		rel := dep.rel
		if rel == m.rel {
			continue // ignore self-references
		}
		if _, err := os.Stat(filepath.Join(string(rel), "go.mod")); err != nil {
			err = fmt.Errorf("%s go.mod not found: %w", rel, err)
			if verbose {
				m.logf("\t%s\n", err)
			}
			if force {
				//TODO log about ignoring?
				continue
			}
			return err
		}
		m.waits = append(m.waits, depWait{dep: dep, done: dones[rel]})
		if verbose {
			m.logf("\t%s => %s\n", dep.mod, rel)
		}
	}
	return nil
}

func (m *module) run(ctx context.Context, args []string) *result {
	if len(args) == 0 { //TODO or dry run (-n?)
		return m.newResult(nil)
	}
	return m.execute(ctx, args)
}

// waitForDeps blocks until all dependency done chans are closed, unless an error result is encountered,
// in which case it will return early. In force mode, errors are ignored.
func (m *module) waitForDeps(ctx context.Context, confirmResult func(Dep) error) error {
	for _, w := range m.waits {
		if w.done != nil {
			select {
			case <-ctx.Done():
				return fmt.Errorf("stopped waiting for deps of %s: %w", m.rel, ctx.Err())
			case <-w.done:
			}
		}
		if err := confirmResult(w.dep); err != nil {
			if force {
				m.logf("\tignoring: %s\n", err)
				continue
			}
			return err
		}
	}
	return nil
}

func (m *module) execute(ctx context.Context, args []string) *result {
	r := m.newResult(nil)

	var cmd *exec.Cmd
	if without {
		cmd = exec.CommandContext(ctx, args[0], args[1:]...)
	} else if goCmd {
		cmd = exec.CommandContext(ctx, "go", args...)
	} else if cmdSh {
		cmd = exec.CommandContext(ctx, "sh", "-c", args[0])
	} else {
		cmd = exec.CommandContext(ctx, "go", "mod")
		cmd.Args = append(cmd.Args, args...)
	}
	cmd.Dir = string(m.rel)
	r.command = new(command)
	cmd.Stdout = &r.output
	cmd.Stderr = &r.output

	r.name = strings.Join(cmd.Args, " ")
	r.err = cmd.Run() //TODO why not just CombinedOutput?
	return r
}
