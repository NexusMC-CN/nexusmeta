package resource

import "regexp"

var velocityPluginID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// parseVelocityPlugin reads the generated velocity-plugin.json descriptor.
// The declaration identifies the Velocity API, not every proxy it might run on.
func parseVelocityPlugin(v any) ([]Component, error) {
	m, ok := object(v)
	if !ok || !velocityPluginID.MatchString(stringValue(m["id"])) || !text(m["main"]) {
		return nil, errDescriptor
	}
	id := stringValue(m["id"])
	name := id
	if value, exists := m["name"]; exists {
		if !text(value) {
			return nil, errDescriptor
		}
		name = stringValue(value)
	}
	version := ""
	if value, exists := m["version"]; exists {
		if !text(value) {
			return nil, errDescriptor
		}
		version = stringValue(value)
	}
	c := component("plugin", "velocity", id, version, name)
	c.Environment = "server"
	if value, exists := m["dependencies"]; exists {
		items, ok := value.([]any)
		if !ok {
			return nil, errDescriptor
		}
		for _, item := range items {
			dependency, ok := object(item)
			if !ok || !velocityPluginID.MatchString(stringValue(dependency["id"])) {
				return nil, errDescriptor
			}
			if optional, exists := dependency["optional"]; exists {
				if _, ok := optional.(bool); !ok {
					return nil, errDescriptor
				}
			}
		}
		c.Dependencies = raw(items)
	}
	if value, exists := m["provides"]; exists {
		items, ok := value.([]any)
		if !ok {
			return nil, errDescriptor
		}
		for _, item := range items {
			if !velocityPluginID.MatchString(stringValue(item)) {
				return nil, errDescriptor
			}
		}
		c.Constraints["provides"] = raw(items)
	}
	return []Component{c}, nil
}

// parseBungeePlugin reads bungee.yml. The same filename is used by BungeeCord
// and Waterfall, but this file alone does not prove Waterfall compatibility.
func parseBungeePlugin(v any) ([]Component, error) {
	m, ok := object(v)
	if !ok || !text(m["name"]) || !text(m["main"]) {
		return nil, errDescriptor
	}
	version := ""
	if value, exists := m["version"]; exists {
		if scalarString(value) == "" {
			return nil, errDescriptor
		}
		version = scalarString(value)
	}
	id := stringValue(m["name"])
	c := component("plugin", "bungeecord", id, version, id)
	c.Environment = "server"
	deps := subset(m, "depends", "softDepends")
	for _, value := range deps {
		items, ok := value.([]any)
		if !ok {
			return nil, errDescriptor
		}
		for _, item := range items {
			if !text(item) {
				return nil, errDescriptor
			}
		}
	}
	c.Dependencies = raw(deps)
	return []Component{c}, nil
}
