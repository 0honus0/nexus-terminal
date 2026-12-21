package registryapi

type Frontend struct {
	ID               string            `json:"pluginId"`
	Version          string            `json:"version"`
	HasBackend       bool              `json:"hasBackend"`
	DependsOn        map[string]string `json:"dependsOn"`
	OptionalServices map[string]string `json:"optionalServices,omitempty"`
	EntryURL         *string           `json:"entryURL"`
}

type PreloginBackend struct {
	Runtime   string    `json:"runtime"`
	Readiness Readiness `json:"readiness"`
}

type PreloginEntry struct {
	Frontend
	Backend *PreloginBackend `json:"backend"`
}
