package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// RelativePath holds a filepath to a module, relative to the working dir.
type RelativePath string

// ModulePath is the module path.
type ModulePath string

type Dep struct {
	rel RelativePath
	mod ModulePath
}

type gomods struct {
	known  map[RelativePath]struct{}
	resMap sync.Map // map[RelativePath]*result
}

func newMods() *gomods {
	return &gomods{}
}

func (g *gomods) run(ctx context.Context, args []string) error {
	var rels []RelativePath
	if err := filepath.WalkDir(".", walkDirFn(ctx, func(rel RelativePath) {
		rels = append(rels, rel)
	})); err != nil {
		return fmt.Errorf("failed to walk file tree: %w", err)
	}

	slices.Sort(rels)
	logf("found %d go.mod files:\n", len(rels))
	for _, rel := range rels {
		logf("\t%s/go.mod\n", rel)
	}

	results := g.executeAll(ctx, rels, args)
	var errs error
	for _, r := range results {
		_, err := r.logs.WriteTo(os.Stderr)
		if err != nil {
			return fmt.Errorf("failed to write logs for %s: %w", r.rel, err)
		}
		if r.command != nil {
			logf("%s$ %s\n", r.rel, r.name)
			//OPT r.output.WriteTo()
			if s := r.output.String(); len(s) > 0 {
				fmt.Printf("\t")
				s = strings.ReplaceAll(s, "\n", "\n\t")
				s = strings.TrimSuffix(s, "\t")
				if !strings.HasSuffix(s, "\n") {
					s += "\n"
				}
				fmt.Print(s)
			}
		} else if r.skipped && verbose {
			logf("%s (skipped)\n", r.rel)
		}
		if r.err != nil {
			fmt.Printf("\terror: %s\n", r.err)
			errs = errors.Join(errs, fmt.Errorf("%s: %w", r.rel, r.err))
		}
	}
	return errs
}

// walkDirFn calls fn for each RelativePath with a go.mod file.
func walkDirFn(ctx context.Context, fn func(RelativePath)) fs.WalkDirFunc {
	return func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if d != nil && d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules":
				return fs.SkipDir
			}
		}
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Base(path) != "go.mod" {
			return nil
		}
		fn(RelativePath(filepath.Dir(path)))
		return nil
	}
}

func matchesSkip(rel RelativePath, skips []string) bool {
	r := filepath.ToSlash(filepath.Clean(string(rel)))
	return slices.ContainsFunc(skips, func(pre string) bool {
		return r == pre || (pre != "." && strings.HasPrefix(r, pre+"/"))
	})
}

// verifyResult returns an error if a known result for rel cannot be found, contains an error, or has an unexpected ModulePath.
func (g *gomods) verifyResult(dep Dep) error {
	rel, mod := dep.rel, dep.mod
	if _, ok := g.known[rel]; !ok {
		return nil // outside walked tree; nothing to check
	}
	v, ok := g.resMap.Load(rel)
	if !ok {
		return fmt.Errorf("%s is missing", rel)
	}
	res := v.(*result)
	if res.err != nil {
		return fmt.Errorf("%s error: %w", rel, res.err)
	}
	if res.skipped {
		return nil // nothing to check since we didn't parse it
	}
	if res.mod != mod {
		return fmt.Errorf("%s: expected module %q but found %q", rel, mod, res.mod)
	}
	return nil
}

func runWithSem(ctx context.Context, sem chan struct{}, m *module, args []string) *result {
	if len(args) == 0 {
		return m.run(ctx, args)
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
		return m.run(ctx, args)
	case <-ctx.Done():
		return m.newResult(ctx.Err())
	}
}

func (g *gomods) executeAll(ctx context.Context, rels []RelativePath, args []string) []*result {
	results := make([]*result, len(rels))
	g.known = make(map[RelativePath]struct{}, len(rels))
	for _, rel := range rels {
		g.known[rel] = struct{}{}
	}

	sem := make(chan struct{}, max(parallelism, 1))
	var wg sync.WaitGroup

	if unordered {
		for i, rel := range rels {
			m := &module{Dep: Dep{rel: rel}}
			if matchesSkip(rel, skips) {
				r := m.newResult(nil)
				r.skipped = true
				results[i] = r
				continue
			}
			wg.Add(1)
			go func(idx int, mod *module) {
				defer wg.Done()
				results[idx] = runWithSem(ctx, sem, mod, args)
			}(i, m)
		}
		wg.Wait()
		return results
	}

	dones := make(map[RelativePath]chan struct{}, len(rels))
	for _, rel := range rels {
		dones[rel] = make(chan struct{})
	}

	mods := make([]*module, len(rels))
	finished := make([]bool, len(rels))

	// Step 1: Handle skipped modules.
	for i, rel := range rels {
		if matchesSkip(rel, skips) {
			m := &module{Dep: Dep{rel: rel}}
			r := m.newResult(nil)
			r.skipped = true
			g.resMap.Store(rel, r)
			results[i] = r
			close(dones[rel])
			finished[i] = true
		}
	}

	// Step 2: Parse go.mod and verify local dependency go.mod existence.
	wd, _ := os.Getwd()
	for i, rel := range rels {
		if finished[i] {
			continue
		}
		m := &module{Dep: Dep{rel: rel}}
		if err := m.listRelative(wd); err != nil {
			r := m.newResult(err)
			g.resMap.Store(rel, r)
			results[i] = r
			close(dones[rel])
			finished[i] = true
			continue
		}
		if err := m.ensureDones(dones); err != nil {
			r := m.newResult(err)
			g.resMap.Store(rel, r)
			results[i] = r
			close(dones[rel])
			finished[i] = true
			continue
		}
		mods[i] = m
	}

	// Step 3: Detect (and in force mode, break) dependency cycles among active modules.
	resolveCycles(mods, finished, func(i int, err error) {
		m := mods[i]
		r := m.newResult(err)
		g.resMap.Store(m.rel, r)
		results[i] = r
		close(dones[m.rel])
		finished[i] = true
	})

	// Step 4: Execute remaining DAG in dependency order.
	for i := range rels {
		if finished[i] {
			continue
		}
		wg.Add(1)
		go func(idx int, mod *module) {
			defer wg.Done()
			var r *result
			if err := mod.waitForDeps(ctx, g.verifyResult); err != nil {
				r = mod.newResult(err)
			} else {
				r = runWithSem(ctx, sem, mod, args)
			}
			g.resMap.Store(mod.rel, r)
			results[idx] = r
			close(dones[mod.rel])
		}(i, mods[i])
	}

	wg.Wait()
	return results
}

func resolveCycles(mods []*module, finished []bool, failModule func(int, error)) {
	idxByRel := make(map[RelativePath]int, len(mods))
	for i, m := range mods {
		if !finished[i] && m != nil {
			idxByRel[m.rel] = i
		}
	}

	if force {
		const (
			unvisited = 0
			visiting  = 1
			visited   = 2
		)
		state := make([]int, len(mods))
		var path []int
		var dfs func(u int)
		dfs = func(u int) {
			state[u] = visiting
			path = append(path, u)
			m := mods[u]
			kept := make([]depWait, 0, len(m.waits))
			for _, w := range m.waits {
				v, ok := idxByRel[w.dep.rel]
				if !ok {
					kept = append(kept, w)
					continue
				}
				switch state[v] {
				case visiting:
					m.logf("\tignoring: dependency cycle: %s\n", formatCycle(mods, path, v))
				case unvisited:
					kept = append(kept, w)
					dfs(v)
				default:
					kept = append(kept, w)
				}
			}
			m.waits = kept
			path = path[:len(path)-1]
			state[u] = visited
		}
		for i := range mods {
			if !finished[i] && mods[i] != nil && state[i] == unvisited {
				dfs(i)
			}
		}
		return
	}

	// Tarjan's strongly connected components over active modules.
	index := 0
	indices := make([]int, len(mods))
	lowlink := make([]int, len(mods))
	onStack := make([]bool, len(mods))
	var stack []int
	var sccs [][]int

	var strongConnect func(u int)
	strongConnect = func(u int) {
		index++
		indices[u] = index
		lowlink[u] = index
		stack = append(stack, u)
		onStack[u] = true

		for _, w := range mods[u].waits {
			v, ok := idxByRel[w.dep.rel]
			if !ok {
				continue
			}
			if indices[v] == 0 {
				strongConnect(v)
				lowlink[u] = min(lowlink[u], lowlink[v])
			} else if onStack[v] {
				lowlink[u] = min(lowlink[u], indices[v])
			}
		}

		if lowlink[u] == indices[u] {
			var scc []int
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				onStack[w] = false
				scc = append(scc, w)
				if w == u {
					break
				}
			}
			if len(scc) > 1 {
				sccs = append(sccs, scc)
			}
		}
	}

	for i := range mods {
		if !finished[i] && mods[i] != nil && indices[i] == 0 {
			strongConnect(i)
		}
	}

	for _, scc := range sccs {
		slices.Sort(scc)
		cycleStr := findCycleInSCC(mods, idxByRel, scc)
		err := fmt.Errorf("dependency cycle: %s", cycleStr)
		for _, i := range scc {
			failModule(i, err)
		}
	}
}

func formatCycle(mods []*module, path []int, target int) string {
	start := slices.Index(path, target)
	var parts []string
	for _, idx := range path[start:] {
		parts = append(parts, string(mods[idx].rel))
	}
	parts = append(parts, string(mods[target].rel))
	return strings.Join(parts, " -> ")
}

func findCycleInSCC(mods []*module, idxByRel map[RelativePath]int, scc []int) string {
	inSCC := make(map[int]bool, len(scc))
	for _, idx := range scc {
		inSCC[idx] = true
	}
	start := scc[0]
	visited := make(map[int]bool, len(scc))
	path := []int{start}
	var found string
	var dfs func(u int) bool
	dfs = func(u int) bool {
		visited[u] = true
		for _, w := range mods[u].waits {
			v, ok := idxByRel[w.dep.rel]
			if !ok || !inSCC[v] {
				continue
			}
			if v == start {
				found = formatCycle(mods, path, start)
				return true
			}
			if !visited[v] {
				path = append(path, v)
				if dfs(v) {
					return true
				}
				path = path[:len(path)-1]
			}
		}
		return false
	}
	if dfs(start) {
		return found
	}
	var parts []string
	for _, idx := range scc {
		parts = append(parts, string(mods[idx].rel))
	}
	return strings.Join(parts, " -> ")
}
