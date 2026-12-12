package config

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type Setting struct{ Key, Value, Source string }

func flatten(prefix string, obj map[string]any, visit func(string, any)) {
	for k, v := range obj {
		key := prefix + k
		if child, ok := v.(map[string]any); ok {
			flatten(key+".", child, visit)
			continue
		}
		if v != nil {
			visit(key, v)
		}
	}
}

func (c *Config) trace(data []byte, source string, repo bool) {
	if c.origins == nil {
		return
	}
	var obj map[string]any
	if json.Unmarshal(data, &obj) != nil {
		return
	}
	flatten("", obj, func(key string, value any) {
		if repo && strings.EqualFold(key, "preset") && value == "" {
			return
		}
		c.SetSource(key, source)
	})
}

func (c *Config) SetSource(key, source string) {
	if c.origins != nil {
		c.origins[strings.ToLower(key)] = source
	}
}

func (c *Config) PresetNames() []string {
	set := map[string]bool{}
	for _, layer := range c.presetLayers {
		for name := range layer.defs {
			set[name] = true
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// Walk the resolved fields directly. JSON omitempty would hide deliberate
// zeroes, including an empty protectedBranches list.
func (c *Config) Settings() ([]Setting, error) {
	resolved, err := c.ResolvePreset()
	if err != nil {
		return nil, err
	}
	var settings []Setting
	var walk func(string, reflect.Value)
	walk = func(prefix string, v reflect.Value) {
		for i := range v.NumField() {
			field := v.Type().Field(i)
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name == "" || name == "workspaces" || name == "$schema" || name == "presets" {
				continue
			}
			key := prefix + name
			value := v.Field(i)
			if value.Kind() == reflect.Struct {
				walk(key+".", value)
				continue
			}
			source := c.origins[strings.ToLower(key)]
			if source == "" {
				source = "default"
			}
			b, _ := json.Marshal(value.Interface())
			text := string(b)
			if (name == "extraArgs" || name == "baseUrl") && !value.IsZero() {
				text = "[redacted]"
			}
			settings = append(settings, Setting{key, text, source})
		}
	}
	walk("", reflect.ValueOf(*c))
	walk("presets."+c.Preset+".", reflect.ValueOf(resolved))
	slices.SortFunc(settings, func(a, b Setting) int { return strings.Compare(a.Key, b.Key) })
	return settings, nil
}
