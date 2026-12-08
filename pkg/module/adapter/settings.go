package adapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
)

// SettingType is the kind of value a Setting holds.
type SettingType string

const (
	// SettingBool is true or false.
	SettingBool SettingType = "bool"
	// SettingInt is a whole number, optionally limited by Min and Max.
	SettingInt SettingType = "int"
	// SettingFloat is a number, optionally limited by Min and Max.
	SettingFloat SettingType = "float"
	// SettingString is free text.
	SettingString SettingType = "string"
	// SettingEnum is the Value of one of Options.
	SettingEnum SettingType = "enum"
)

// Setting declares one value the user can change on the Modules page. A
// module lists its settings in Metadata.Settings; the host shows a form for
// them, stores what the user enters and hands every value to the module
// when it loads it (see Configurable). The module keeps no settings file of
// its own.
type Setting struct {
	// Key names the value. It must be unique within the module and should
	// not change between versions, or the stored value is lost.
	Key  string      `json:"key"`
	Type SettingType `json:"type"`
	// Label is the name shown to the user, by locale ("en", "ja"). The
	// host falls back to "en" and then to Key.
	Label map[string]string `json:"label,omitempty"`
	// Description is an optional explanation shown under the label, by
	// locale like Label.
	Description map[string]string `json:"description,omitempty"`
	// Default is the value used until the user changes it. It is required
	// and must be valid for Type.
	Default any `json:"default"`
	// Min and Max limit a SettingInt or SettingFloat.
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// Options are the choices of a SettingEnum.
	Options []SettingOption `json:"options,omitempty"`
}

// SettingOption is one choice of a SettingEnum.
type SettingOption struct {
	Value string `json:"value"`
	// Label is the name shown to the user, by locale like Setting.Label.
	// The host falls back to Value.
	Label map[string]string `json:"label,omitempty"`
}

// SettingValues holds the value of every declared setting by key: bool for
// SettingBool, int64 for SettingInt, float64 for SettingFloat and string
// for SettingString and SettingEnum.
type SettingValues map[string]any

// Bool returns the bool setting key, or false if there is none.
func (v SettingValues) Bool(key string) bool {
	b, _ := v[key].(bool)
	return b
}

// Int returns the int setting key, or 0 if there is none.
func (v SettingValues) Int(key string) int {
	n, _ := v[key].(int64)
	return int(n)
}

// Float returns the float setting key, or 0 if there is none.
func (v SettingValues) Float(key string) float64 {
	switch n := v[key].(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	}
	return 0
}

// String returns the string or enum setting key, or "" if there is none.
func (v SettingValues) String(key string) string {
	s, _ := v[key].(string)
	return s
}

// Configurable is implemented by a module that declares settings
// (Metadata.Settings).
type Configurable interface {
	// Configure receives the value of every declared setting. It is called
	// once, before Initialize; a changed setting reaches the module only
	// when the host loads it again. Report a value the module cannot use
	// from Initialize.
	Configure(values SettingValues)
}

// DriverConfigurable is implemented by a module of a driver program whose
// driver declares settings (the Metadata.Settings of plugin.Driver). They
// are shared by all modules of the driver.
type DriverConfigurable interface {
	// ConfigureDriver receives the value of every setting of the driver.
	// It is called once, before Configure and Initialize.
	ConfigureDriver(values SettingValues)
}

var settingKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateSettings checks the settings a module declares.
func ValidateSettings(defs []Setting) error {
	seen := make(map[string]bool, len(defs))
	for _, d := range defs {
		if !settingKey.MatchString(d.Key) {
			return fmt.Errorf("invalid setting key %q", d.Key)
		}
		if seen[d.Key] {
			return fmt.Errorf("duplicate setting %s", d.Key)
		}
		seen[d.Key] = true
		if err := d.validate(); err != nil {
			return fmt.Errorf("setting %s: %w", d.Key, err)
		}
	}
	return nil
}

func (d Setting) validate() error {
	switch d.Type {
	case SettingBool, SettingString:
	case SettingInt, SettingFloat:
		if d.Min != nil && d.Max != nil && *d.Min > *d.Max {
			return errors.New("min is greater than max")
		}
	case SettingEnum:
		if len(d.Options) == 0 {
			return errors.New("no options")
		}
		seen := make(map[string]bool, len(d.Options))
		for _, o := range d.Options {
			if seen[o.Value] {
				return fmt.Errorf("duplicate option %q", o.Value)
			}
			seen[o.Value] = true
		}
	default:
		return fmt.Errorf("unknown type %q", d.Type)
	}
	if d.Default == nil {
		return errors.New("no default")
	}
	if _, exact := d.coerce(d.Default); !exact {
		return fmt.Errorf("default %v is not a valid %s", d.Default, d.Type)
	}
	return nil
}

// ResolveSettings returns the value of every setting in defs: the one in
// values if it is valid, otherwise the default. Numbers outside Min and Max
// are moved to the nearest limit, and keys that are not declared are
// dropped. Both the host and the module apply it, so a module always gets
// a complete and valid set.
func ResolveSettings(defs []Setting, values map[string]any) SettingValues {
	out := make(SettingValues, len(defs))
	for _, d := range defs {
		v, ok := values[d.Key]
		if ok {
			v, _ = d.coerce(v)
		}
		if v == nil {
			v, _ = d.coerce(d.Default)
		}
		if v == nil {
			// An invalid declaration; the host rejects those earlier.
			continue
		}
		out[d.Key] = v
	}
	return out
}

// coerce returns v as the Go type of the setting, or nil if v does not
// fit. exact is false if v was unusable or had to be moved into range.
func (d Setting) coerce(v any) (out any, exact bool) {
	switch d.Type {
	case SettingBool:
		if b, ok := v.(bool); ok {
			return b, true
		}
	case SettingString:
		if s, ok := v.(string); ok {
			return s, true
		}
	case SettingEnum:
		if s, ok := v.(string); ok && slices.ContainsFunc(d.Options, func(o SettingOption) bool { return o.Value == s }) {
			return s, true
		}
	case SettingInt:
		// 2^53: beyond it a JSON number no longer holds every integer.
		if n, ok := number(v); ok && n == math.Trunc(n) && math.Abs(n) <= 1<<53 {
			c := d.clamp(n)
			return int64(c), c == n
		}
	case SettingFloat:
		if n, ok := number(v); ok {
			c := d.clamp(n)
			return c, c == n
		}
	}
	return nil, false
}

func (d Setting) clamp(n float64) float64 {
	if d.Min != nil && n < *d.Min {
		n = *d.Min
	}
	if d.Max != nil && n > *d.Max {
		n = *d.Max
	}
	if d.Type == SettingInt {
		// A fractional limit must not produce a fractional int.
		if d.Min != nil && n < math.Ceil(*d.Min) {
			n = math.Ceil(*d.Min)
		}
		if d.Max != nil && n > math.Floor(*d.Max) {
			n = math.Floor(*d.Max)
		}
	}
	return n
}

// number returns v as a float64 if it is a finite number, however it was
// decoded or built.
func number(v any) (float64, bool) {
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case float32:
		n = float64(x)
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return 0, false
		}
		n = f
	default:
		return 0, false
	}
	return n, !math.IsNaN(n) && !math.IsInf(n, 0)
}

// Removable is implemented by a module of a driver program that the driver
// can take out on its own (plugin.DriverOps.Remove). The host then offers
// to uninstall the module without its driver.
type Removable interface {
	RemoveAble() bool
}
