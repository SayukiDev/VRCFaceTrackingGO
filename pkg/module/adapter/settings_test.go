package adapter

import (
	"encoding/json"
	"reflect"
	"testing"
	"testing/fstest"
)

func ptr(f float64) *float64 { return &f }

var testSettings = []Setting{
	{Key: "on", Type: SettingBool, Default: true},
	{Key: "port", Type: SettingInt, Default: 8888, Min: ptr(1), Max: ptr(65535)},
	{Key: "gain", Type: SettingFloat, Default: 1.5, Min: ptr(0), Max: ptr(2)},
	{Key: "host", Type: SettingString, Default: "127.0.0.1"},
	{Key: "mode", Type: SettingEnum, Default: "a", Options: []SettingOption{{Value: "a"}, {Value: "b"}}},
}

func TestValidateSettings(t *testing.T) {
	if err := ValidateSettings(testSettings); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSettings(nil); err != nil {
		t.Fatal(err)
	}
	for name, defs := range map[string][]Setting{
		"no key":                {{Type: SettingBool, Default: true}},
		"bad key":               {{Key: "a b", Type: SettingBool, Default: true}},
		"duplicate key":         {{Key: "a", Type: SettingBool, Default: true}, {Key: "a", Type: SettingBool, Default: false}},
		"unknown type":          {{Key: "a", Type: "color", Default: "red"}},
		"no default":            {{Key: "a", Type: SettingString}},
		"default of wrong type": {{Key: "a", Type: SettingInt, Default: "1"}},
		"fractional int":        {{Key: "a", Type: SettingInt, Default: 1.5}},
		"default below min":     {{Key: "a", Type: SettingInt, Default: 0, Min: ptr(1)}},
		"default above max":     {{Key: "a", Type: SettingFloat, Default: 3.0, Max: ptr(2)}},
		"min above max":         {{Key: "a", Type: SettingInt, Default: 1, Min: ptr(2), Max: ptr(1)}},
		"enum without options":  {{Key: "a", Type: SettingEnum, Default: "x"}},
		"default not an option": {{Key: "a", Type: SettingEnum, Default: "c", Options: []SettingOption{{Value: "a"}}}},
		"duplicate option":      {{Key: "a", Type: SettingEnum, Default: "a", Options: []SettingOption{{Value: "a"}, {Value: "a"}}}},
	} {
		if err := ValidateSettings(defs); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestResolveSettings(t *testing.T) {
	defaults := SettingValues{"on": true, "port": int64(8888), "gain": 1.5, "host": "127.0.0.1", "mode": "a"}
	for name, tc := range map[string]struct {
		in   map[string]any
		want SettingValues
	}{
		"nothing stored": {nil, defaults},
		"valid values": {
			map[string]any{"on": false, "port": 9000.0, "gain": 0.5, "host": "", "mode": "b"},
			SettingValues{"on": false, "port": int64(9000), "gain": 0.5, "host": "", "mode": "b"},
		},
		"wrong types fall back": {
			map[string]any{"on": "yes", "port": "9000", "gain": true, "host": 1.0, "mode": 2.0},
			defaults,
		},
		"numbers are moved into range": {
			map[string]any{"port": 0.0, "gain": 9.0},
			SettingValues{"on": true, "port": int64(1), "gain": 2.0, "host": "127.0.0.1", "mode": "a"},
		},
		"fractional int and unknown option fall back": {
			map[string]any{"port": 80.5, "mode": "c"},
			defaults,
		},
		"unknown keys are dropped": {map[string]any{"extra": 1.0}, defaults},
		"an int is a valid float":  {map[string]any{"gain": int64(1)}, SettingValues{"on": true, "port": int64(8888), "gain": 1.0, "host": "127.0.0.1", "mode": "a"}},
	} {
		if got := ResolveSettings(testSettings, tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

// What the host encodes must resolve to the same values in the module.
func TestSettingValuesSurviveJSON(t *testing.T) {
	want := ResolveSettings(testSettings, map[string]any{"port": 9000.0, "mode": "b"})
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	got := ResolveSettings(testSettings, decoded)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if !got.Bool("on") || got.Int("port") != 9000 || got.Float("gain") != 1.5 || got.String("host") != "127.0.0.1" || got.String("mode") != "b" {
		t.Fatalf("getters disagree with %v", got)
	}
	if got.Bool("port") || got.Int("host") != 0 || got.Float("missing") != 0 || got.String("on") != "" {
		t.Fatal("a getter of the wrong type must return the zero value")
	}
	if got.Float("port") != 9000 {
		t.Fatal("Float must accept an int setting")
	}
}

func TestLoadMetadataSettings(t *testing.T) {
	fsys := fstest.MapFS{"metadata.json": {Data: []byte(`{"name":"Test","settings":[
		{"key":"port","type":"int","label":{"en":"Port","ja":"ポート"},"default":8888,"min":1,"max":65535}]}`)}}
	md, err := LoadMetadata(fsys, "metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateSettings(md.Settings); err != nil {
		t.Fatal(err)
	}
	if len(md.Settings) != 1 || md.Settings[0].Label["ja"] != "ポート" || *md.Settings[0].Max != 65535 {
		t.Fatalf("settings = %+v", md.Settings)
	}
	if got := ResolveSettings(md.Settings, nil).Int("port"); got != 8888 {
		t.Fatalf("default port = %d", got)
	}
}
