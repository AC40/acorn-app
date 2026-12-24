package acp

// ModelInfo mirrors the protocol type ModelInfo. It is shared by the agents
// and native packages.
type ModelInfo struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Description   *string       `json:"description"`
	ContextWindow *int          `json:"contextWindow"`
	Options       []ModelOption `json:"options"`
}

// ModelOption is a per-model setting such as effort.
type ModelOption struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Values  []string `json:"values"`
	Default string   `json:"default"`
}

// ModelsFrom builds the model list from a session's config options (model
// category) or the older models state. Select options of categories
// thought_level, speed and model_config become per-model options.
func ModelsFrom(cfg []ConfigOption, models *SessionModelState) []ModelInfo {
	var extra []ModelOption
	for _, o := range cfg {
		if o.Type != "select" && o.Type != "" {
			continue
		}
		switch o.Category {
		case "thought_level", "speed", "model_config":
		default:
			continue
		}
		mo := ModelOption{ID: o.ID, Name: o.Name, Default: o.Current(), Values: []string{}}
		for _, v := range o.Options {
			mo.Values = append(mo.Values, v.Value)
		}
		extra = append(extra, mo)
	}
	if extra == nil {
		extra = []ModelOption{}
	}
	var out []ModelInfo
	if mo := findOption(cfg, "model"); mo != nil {
		for _, v := range mo.Options {
			mi := ModelInfo{ID: v.Value, Name: v.Name, Options: extra}
			if v.Description != "" {
				d := v.Description
				mi.Description = &d
			}
			out = append(out, mi)
		}
		return out
	}
	if models != nil {
		for _, m := range models.AvailableModels {
			mi := ModelInfo{ID: m.ModelID, Name: m.Name, Options: extra}
			if m.Description != "" {
				d := m.Description
				mi.Description = &d
			}
			out = append(out, mi)
		}
	}
	return out
}
