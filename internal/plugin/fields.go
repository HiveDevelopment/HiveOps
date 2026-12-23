package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var ErrSettings = errors.New("invalid plugin settings")

type settingsError string

func (e settingsError) Error() string { return string(e) }
func (e settingsError) Unwrap() error { return ErrSettings }

// Refuse is an error from Open whose text the owner reads on the plugin page.
func Refuse(text string) error { return settingsError(text) }

const (
	KindText   = "text"   // Min and Max count characters
	KindNumber = "number" // a whole number from Min to Max
	KindSwitch = "switch"
	KindChoice = "choice" // the Value of one of Options
	KindList   = "list"   // Min to Max rows, each with its own Fields
)

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// Field is one setting. The owner page and the checks are both made from it, and
// the plugin receives JSON with every Key present and within its limits. Values
// are shown to owners, so a field must never hold a password or key.
type Field struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Help    string   `json:"help"`
	Kind    string   `json:"kind"`
	Default any      `json:"default"`
	Min     int      `json:"min"`
	Max     int      `json:"max"`
	Options []Option `json:"options,omitempty"`
	Fields  []Field  `json:"fields,omitempty"`
}

// check returns complete, valid values. A key that is missing takes its default,
// so that a newer plugin can add a setting.
func check(fields []Field, raw json.RawMessage) (map[string]any, error) {
	given := map[string]json.RawMessage{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &given); err != nil {
			return nil, settingsError("the settings are not in the expected form")
		}
	}
	result := map[string]any{}
	for _, f := range fields {
		value, ok := given[f.Key]
		delete(given, f.Key)
		if !ok {
			encoded, err := json.Marshal(f.Default)
			if err != nil {
				return nil, err
			}
			value = encoded
		}
		v, err := f.value(value)
		if err != nil {
			return nil, err
		}
		result[f.Key] = v
	}
	if len(given) > 0 {
		return nil, settingsError("the settings contain something this plugin does not know")
	}
	return result, nil
}

func (f Field) value(raw json.RawMessage) (any, error) {
	wrong := settingsError(f.Label + " is not filled in correctly")
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, wrong
	}
	limits := strconv.Itoa(f.Min) + " to " + strconv.Itoa(f.Max)
	switch f.Kind {
	case KindSwitch:
		var v bool
		if json.Unmarshal(raw, &v) != nil {
			return nil, wrong
		}
		return v, nil
	case KindNumber:
		var v int
		if json.Unmarshal(raw, &v) != nil || v < f.Min || v > f.Max {
			return nil, settingsError(f.Label + " must be a whole number from " + limits)
		}
		return v, nil
	case KindText, KindChoice:
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return nil, wrong
		}
		if f.Kind == KindChoice {
			if !slices.ContainsFunc(f.Options, func(o Option) bool { return o.Value == v }) {
				return nil, wrong
			}
			return v, nil
		}
		v = strings.TrimSpace(v)
		if n := utf8.RuneCountInString(v); n < f.Min || n > f.Max || strings.ContainsFunc(v, unicode.IsControl) {
			return nil, settingsError(f.Label + " must be one line of " + limits + " characters")
		}
		return v, nil
	case KindList:
		var rows []json.RawMessage
		if json.Unmarshal(raw, &rows) != nil {
			return nil, wrong
		}
		if len(rows) < f.Min || len(rows) > f.Max {
			return nil, settingsError(f.Label + " must have " + limits + " rows")
		}
		result := []map[string]any{}
		for _, row := range rows {
			v, err := check(f.Fields, row)
			if err != nil {
				return nil, err
			}
			result = append(result, v)
		}
		return result, nil
	}
	return nil, wrong
}
