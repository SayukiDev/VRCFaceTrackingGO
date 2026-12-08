package router

import (
	"github.com/SayukiDev/VRCFaceTrackingGO/internal/manager"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/adapter"
	"github.com/SayukiDev/VRCFaceTrackingGO/pkg/module/plugin"
)

// Config is one entry of the user's module list: which module, whether it
// is enabled and which tracking kinds it may claim. The slice order is the
// priority order.
type Config struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	// Eye / Expression restrict what the module is asked for. A module set
	// to Expression only leaves eye tracking for the next module in line.
	Eye        bool `json:"eye"`
	Expression bool `json:"expression"`
}

// Details is the static information of a module or driver as the UI shows
// it.
type Details struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Author      string `json:"author"`
	Version     string `json:"version"`
	PageURL     string `json:"pageUrl"`
	// UsageInstructions tell the user what to set up before using it.
	UsageInstructions string   `json:"usageInstructions"`
	Icons             []string `json:"icons"` // data: URIs
	// Settings are the settings it declares; those of a driver are shared
	// by its modules. Their values are kept outside the router
	// (service.ModuleSettings).
	Settings []adapter.Setting `json:"settings"`
}

// NewDetails returns the UI view of a module's or driver's identity.
func NewDetails(id plugin.Identity) Details {
	md := id.Metadata
	return Details{
		ID:                id.ID,
		Name:              md.Name,
		Description:       md.Description,
		Author:            md.Author,
		Version:           md.Version,
		PageURL:           md.PageURL,
		UsageInstructions: md.UsageInstructions,
		Icons:             EncodeIcons(md.Icons),
		Settings:          md.Settings,
	}
}

// Activity is what a loaded module is doing.
type Activity struct {
	// Active is true when at least one tracking kind is switched on.
	Active bool `json:"active"`
	// UsingEye / UsingExpression say what the module was granted; the
	// *Active flags say whether that data is currently passed through.
	UsingEye         bool `json:"usingEye"`
	UsingExpression  bool `json:"usingExpression"`
	EyeActive        bool `json:"eyeActive"`
	ExpressionActive bool `json:"expressionActive"`
}

// Registered describes an installed module for the Modules page: its
// static metadata, the user's setting and whether it is currently loaded.
type Registered struct {
	Details `json:",inline"`
	// Driver is the ID of the driver containing the module, if any.
	Driver string `json:"driver"`
	// RemoveAble says a module of a driver can be uninstalled without the
	// driver.
	RemoveAble         bool `json:"removable"`
	SupportsEye        bool `json:"supportsEye"`
	SupportsExpression bool `json:"supportsExpression"`
	Enabled            bool `json:"enabled"`
	UseEye             bool `json:"useEye"`
	UseExpression      bool `json:"useExpression"`
	Loaded             bool `json:"loaded"`
	Activity           `json:",inline"`
}

func defaultConfig(desc manager.Info) Config {
	return Config{
		ID:         desc.ID,
		Enabled:    true,
		Eye:        desc.Supported.Eye,
		Expression: desc.Supported.Expression,
	}
}

func (r *Router) infoLocked(id string) (manager.Info, bool) {
	for _, info := range r.registry {
		if info.ID == id {
			return info, true
		}
	}
	return manager.Info{}, false
}

// Config returns the current module list in priority order.
func (r *Router) Config() []Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Config(nil), r.config...)
}

// SetConfig replaces the module list. Unknown IDs are dropped; installed
// modules missing from cfg are appended with their defaults so nothing
// disappears. Before the first Refresh cfg is kept as is. It does not
// re-initialise anything; call Initialize afterwards.
func (r *Router) SetConfig(cfg []Config) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.config = r.normalizeLocked(cfg)
}

func (r *Router) normalizeLocked(cfg []Config) []Config {
	if r.registry == nil {
		return append([]Config(nil), cfg...)
	}
	seen := make(map[string]bool, len(r.registry))
	out := make([]Config, 0, len(r.registry))
	for _, c := range cfg {
		desc, ok := r.infoLocked(c.ID)
		if !ok || seen[c.ID] {
			continue
		}
		seen[c.ID] = true
		// Never claim a kind the module cannot provide.
		c.Eye = c.Eye && desc.Supported.Eye
		c.Expression = c.Expression && desc.Supported.Expression
		out = append(out, c)
	}
	for _, desc := range r.registry {
		if !seen[desc.ID] {
			out = append(out, defaultConfig(desc))
		}
	}
	return out
}

// Catalog returns every installed module in priority order with its
// setting and runtime state.
func (r *Router) Catalog() []Registered {
	r.mu.Lock()
	defer r.mu.Unlock()

	loaded := make(map[string]*entry, len(r.entries))
	for _, e := range r.entries {
		loaded[e.info.ID] = e
	}

	out := make([]Registered, 0, len(r.config))
	for _, c := range r.config {
		desc, ok := r.infoLocked(c.ID)
		if !ok {
			continue
		}
		reg := Registered{
			Details:            NewDetails(desc.Identity),
			Driver:             desc.Driver,
			RemoveAble:         desc.RemoveAble,
			SupportsEye:        desc.Supported.Eye,
			SupportsExpression: desc.Supported.Expression,
			Enabled:            c.Enabled,
			UseEye:             c.Eye,
			UseExpression:      c.Expression,
		}
		if e, ok := loaded[c.ID]; ok {
			reg.Loaded = true
			reg.Activity = e.info.Activity
		}
		out = append(out, reg)
	}
	return out
}
