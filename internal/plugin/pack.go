package plugin

import (
	"archive/zip"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// Pack writes a plugin file. programs has the built program for each system, such as
// "linux/amd64", and web the built pages, or nil for none.
func Pack(out io.Writer, d Definition, programs map[string]string, web fs.FS) error {
	z := zip.NewWriter(out)
	add := func(name string, in io.Reader) error {
		w, err := z.Create(name)
		if err == nil {
			_, err = io.Copy(w, in)
		}
		return err
	}
	inside, systems := map[string]string{}, []string{}
	for system := range programs {
		inside[system] = "bin/" + strings.ReplaceAll(system, "/", "-")
		systems = append(systems, system)
	}
	manifest, err := json.MarshalIndent(Describe(d, inside), "", "  ")
	if err != nil {
		return err
	}
	if err = add("plugin.json", strings.NewReader(string(manifest)+"\n")); err != nil {
		return err
	}
	slices.Sort(systems)
	for _, system := range systems {
		f, err := os.Open(programs[system])
		if err != nil {
			return err
		}
		err = add(inside[system], f)
		f.Close()
		if err != nil {
			return err
		}
	}
	if web != nil {
		err = fs.WalkDir(web, ".", func(name string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			f, err := web.Open(name)
			if err != nil {
				return err
			}
			defer f.Close()
			return add(path.Join("web", name), f)
		})
		if err != nil {
			return err
		}
	}
	return z.Close()
}
