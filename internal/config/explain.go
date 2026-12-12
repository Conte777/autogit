package config

import (
	"encoding/json"
	"maps"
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

func (c *Config) trace(data []byte, source string) {
	if c.origins == nil {
		return
	}
	var obj map[string]any
	if json.Unmarshal(data, &obj) != nil {
		return
	}
	flatten("", obj, func(key string, _ any) { c.SetSource(key, source) })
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

func (c *Config) Settings() ([]Setting, error) {
	data, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if err = json.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	delete(obj, "workspaces")
	delete(obj, "$schema")
	resolved, err := c.ResolvePreset()
	if err != nil {
		return nil, err
	}
	data, err = json.Marshal(resolved)
	if err != nil {
		return nil, err
	}
	var format map[string]any
	if err = json.Unmarshal(data, &format); err != nil {
		return nil, err
	}
	obj["presets"] = map[string]any{c.Preset: format}
	var settings []Setting
	flatten("", obj, func(key string, value any) {
		source := c.origins[strings.ToLower(key)]
		if source == "" {
			source = "default"
		}
		b, _ := json.Marshal(value)
		text := string(b)
		if strings.HasSuffix(key, ".extraArgs") || strings.HasSuffix(key, ".baseUrl") {
			text = "[redacted]"
		}
		settings = append(settings, Setting{key, text, source})
	})
	slices.SortFunc(settings, func(a, b Setting) int { return strings.Compare(a.Key, b.Key) })
	return settings, nil
}
