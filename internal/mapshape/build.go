package mapshape

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
)

const (
	// Folder is where the drawings are, inside the data folder of HiveOps.
	Folder    = "map-drawings"
	Extension = ".hivemap"

	depth = 8
)

var mapFile = regexp.MustCompile(`^[a-z0-9][a-z0-9_]{0,63}$`)

// find lists the files that may hold a map, by its name. A game often has the
// same map more than once, made for different versions.
func find(folder string) (map[string][]string, error) {
	result, been := map[string][]string{}, map[string]bool{}
	var walk func(string, int) error
	walk = func(folder string, left int) error {
		real, err := filepath.EvalSymlinks(folder)
		if err != nil || been[real] || left == 0 {
			return err
		}
		been[real] = true
		entries, err := os.ReadDir(folder)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			path := filepath.Join(folder, entry.Name())
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			if info.IsDir() {
				_ = walk(path, left-1) // one closed folder does not end the search
				continue
			}
			name, ok := strings.CutSuffix(strings.ToLower(entry.Name()), ".ff")
			own := strings.EqualFold(filepath.Base(folder), name) // usermaps/name/name.ff
			if ok && info.Mode().IsRegular() && info.Size() > 1<<20 && mapFile.MatchString(name) && !strings.HasSuffix(name, "_load") && (own || strings.HasPrefix(name, "mp_")) {
				result[name] = append(result[name], path)
			}
		}
		return nil
	}
	return result, walk(folder, depth)
}

// Build draws every map found under a copy of the game, and its soldiers and
// weapons, and saves the drawings.
// The game files are only read.
func Build(ctx context.Context, game, data string, report io.Writer) error {
	files, err := find(game)
	if err != nil {
		return fmt.Errorf("cannot read that folder: %w", err)
	}
	if len(files) == 0 {
		return errors.New("no map files were found there; name the folder of the game, which has a folder called zone")
	}
	target := filepath.Join(data, Folder)
	if err = os.MkdirAll(target, 0o750); err != nil {
		return err
	}
	// Without them the live match shows simple shapes, so this may fail.
	if v, data, err := drawFigures(ctx, game); err != nil {
		fmt.Fprintf(report, "%-24s not drawn: %v\n", "soldiers and weapons", err)
	} else if err = save(filepath.Join(target, FiguresFile), data); err != nil {
		return err
	} else {
		fmt.Fprintf(report, "%-24s %d weapons, %d KB\n", "soldiers and weapons", len(v.Weapons), len(data)/1024)
	}
	names := []string{}
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	// Each map needs several hundred megabytes for a few seconds.
	slots := make(chan struct{}, max(1, min(4, runtime.NumCPU()/2)))
	var wait sync.WaitGroup
	var mu sync.Mutex
	made := 0
	for _, name := range names {
		slots <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			defer func() { <-slots }()
			v, err := best(ctx, files[name])
			if err == nil {
				err = save(filepath.Join(target, name+Extension), v.Data)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fmt.Fprintf(report, "%-24s not drawn: %v\n", name, err)
				return
			}
			made++
			note := ""
			if v.Models*2 < v.Placed {
				note = ", without most of the objects that stand in it"
			}
			fmt.Fprintf(report, "%-24s %d lines, %d KB%s\n", name, v.Lines, len(v.Data)/1024, note)
		}()
	}
	wait.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fmt.Fprintf(report, "\n%d of %d maps are ready in %s\n", made, len(names), target)
	if made == 0 {
		return errors.New("none of the maps could be drawn")
	}
	return nil
}

// best tries the files of one map until one gives nearly everything in it.
func best(ctx context.Context, paths []string) (Drawing, error) {
	var result Drawing
	problem := errFormat
	for _, path := range paths {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		v, err := Draw(path)
		if err != nil {
			if result.Data == nil {
				problem = err
			}
			continue
		}
		if result.Data == nil || v.Models > result.Models {
			result, problem = v, nil
		}
		if v.Models*10 >= v.Placed*8 {
			break
		}
	}
	return result, problem
}

// save replaces a drawing in one step, so nobody is given half of one.
func save(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".drawing-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o640)
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
