package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Editable lists the file options the website may change. Where HiveOps listens,
// its database, its keys and shadow mode stay with whoever has the host.
var Editable = []string{"public_web", "public_chat", "monitoring", "web_allowlist", "trusted_proxies", "import_batch_pause_ms", "rcon_timeout_ms", "rcon_min_interval_ms", "rcon_workers", "rcon_queue_size"}

// Option is one editable value as it stands in the file.
type Option struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Value is what the file holds, or null when it does not set the option.
	Value json.RawMessage `json:"value"`
	// Fixed is the environment variable that overrides the file, if one is set.
	Fixed string `json:"fixed,omitempty"`
}

var ErrEdit = errors.New("invalid settings file change")

type editError string

func (e editError) Error() string { return string(e) }
func (e editError) Unwrap() error { return ErrEdit }

type entry struct {
	key   string
	value json.RawMessage
}

func readEntries(path string) ([]entry, error) {
	if _, err := readApplicationFile(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read application configuration file")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if _, err = d.Token(); err != nil {
		return nil, errors.New("invalid application configuration")
	}
	list := []entry{}
	for d.More() {
		key, err := d.Token()
		var v entry
		if err == nil {
			err = d.Decode(&v.value)
		}
		if err != nil {
			return nil, errors.New("invalid application configuration")
		}
		v.key, _ = key.(string)
		list = append(list, v)
	}
	return list, nil
}

// ReadOptions returns the editable options of an application file.
func ReadOptions(path string) ([]Option, error) {
	list, err := readEntries(path)
	if err != nil {
		return nil, err
	}
	result := []Option{}
	for _, name := range Editable {
		option := fileOptions[name]
		v := Option{Name: name, Kind: option.kind, Value: json.RawMessage("null")}
		if os.Getenv(option.env) != "" {
			v.Fixed = option.env
		}
		if i := slices.IndexFunc(list, func(e entry) bool { return e.key == name }); i >= 0 {
			v.Value = list[i].value
		}
		result = append(result, v)
	}
	return result, nil
}

// SaveOptions changes only editable options and keeps every other line's value.
// A null value removes the option, so its default applies. The complete new file
// has to load before it replaces the old one, which stays beside it. accept can
// still refuse the resulting configuration.
func SaveOptions(path string, changes map[string]json.RawMessage, accept func(Config) error) error {
	list, err := readEntries(path)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(changes))
	for name := range changes {
		if !slices.Contains(Editable, name) {
			return editError("that option can only be changed in the file itself")
		}
		if os.Getenv(fileOptions[name].env) != "" {
			return editError("an environment variable on the host already sets " + name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		value := bytes.TrimSpace(changes[name])
		i := slices.IndexFunc(list, func(e entry) bool { return e.key == name })
		if len(value) > 0 && !json.Valid(value) {
			return editError("a value is not valid")
		}
		switch {
		case len(value) == 0 || bytes.Equal(value, []byte("null")):
			if i >= 0 {
				list = slices.Delete(list, i, i+1)
			}
		case i >= 0:
			list[i].value = value
		default:
			list = append(list, entry{name, value})
		}
	}
	var body bytes.Buffer
	body.WriteByte('{')
	for i, v := range list {
		if i > 0 {
			body.WriteByte(',')
		}
		body.WriteString(strconv.Quote(v.key) + ":")
		body.Write(v.value)
	}
	body.WriteByte('}')
	var pretty bytes.Buffer
	if err = json.Indent(&pretty, body.Bytes(), "", "  "); err != nil {
		return editError("a value is not valid")
	}
	pretty.WriteByte('\n')

	info, err := os.Stat(path)
	if err != nil {
		return errors.New("cannot read application configuration file")
	}
	// Relative paths in the file count from its folder, so the check runs there too.
	temporary, err := os.CreateTemp(filepath.Dir(path), ".hiveops-*.json")
	if err != nil {
		return editError("HiveOps cannot write in the settings file's folder")
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(pretty.Bytes())
	if err == nil {
		err = temporary.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = temporary.Sync()
	}
	if e := temporary.Close(); err == nil {
		err = e
	}
	if err != nil {
		return editError("HiveOps cannot write the settings file")
	}
	c, err := LoadFile(temporary.Name())
	if err != nil {
		return editError("not saved: " + strings.TrimPrefix(err.Error(), "HIVEOPS_"))
	}
	if err = accept(c); err != nil {
		return err
	}
	previous, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path+".previous", previous, info.Mode().Perm())
	}
	if err == nil {
		err = os.Rename(temporary.Name(), path)
	}
	if err != nil {
		return editError("HiveOps cannot replace the settings file")
	}
	return nil
}
