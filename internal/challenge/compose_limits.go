package challenge

import (
	"strconv"

	"gopkg.in/yaml.v3"
)

// ComposeLimit is one docker compose service key derived from
// deploy.resources, e.g. {Key: "mem_limit", Value: "64M", Tag: "!!str"}.
type ComposeLimit struct {
	Key   string
	Value string
	Tag   string // YAML tag: !!str, !!float or !!int
}

// ComposeLimits maps deploy.resources onto docker compose service keys:
// cpu -> cpus, memory -> mem_limit, pids -> pids_limit. The schema
// already restricts cpu to a decimal and memory to <n>[KMG], which
// docker accepts as-is. disk has no portable compose equivalent and is
// not mapped. A nil receiver yields no limits.
func (r *Resources) ComposeLimits() []ComposeLimit {
	if r == nil {
		return nil
	}
	var out []ComposeLimit
	if r.CPU != "" {
		out = append(out, ComposeLimit{Key: "cpus", Value: r.CPU, Tag: "!!float"})
	}
	if r.Memory != "" {
		out = append(out, ComposeLimit{Key: "mem_limit", Value: r.Memory, Tag: "!!str"})
	}
	if r.PIDs > 0 {
		out = append(out, ComposeLimit{Key: "pids_limit", Value: strconv.Itoa(r.PIDs), Tag: "!!int"})
	}
	return out
}

// MissingComposeLimits returns the limits a compose service mapping
// does not set yet, either directly or as deploy.resources.limits (compose
// refuses a file that sets both). A value the author wrote in
// docker-compose.yml wins over the manifest.
func MissingComposeLimits(service *yaml.Node, limits []ComposeLimit) []ComposeLimit {
	swarm := MappingValue(MappingValue(MappingValue(service, "deploy"), "resources"), "limits")
	var out []ComposeLimit
	for _, l := range limits {
		if !HasMappingKey(service, l.Key) && !HasMappingKey(swarm, swarmLimitKey[l.Key]) {
			out = append(out, l)
		}
	}
	return out
}

// swarmLimitKey names each limit under deploy.resources.limits.
var swarmLimitKey = map[string]string{"cpus": "cpus", "mem_limit": "memory", "pids_limit": "pids"}

// MappingValue returns the value of key in the YAML mapping m, or nil.
func MappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// AppendComposeLimits adds each limit as a key/value pair to the service
// mapping node.
func AppendComposeLimits(service *yaml.Node, limits []ComposeLimit) {
	for _, l := range limits {
		service.Content = append(service.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: l.Key},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: l.Tag, Value: l.Value},
		)
	}
}

// IsBuiltService reports whether a compose service mapping has a build
// section, i.e. it is the challenge's own image rather than a
// third-party service such as a database.
func IsBuiltService(service *yaml.Node) bool {
	return HasMappingKey(service, "build")
}

// HasMappingKey reports whether the YAML mapping m has the given key.
func HasMappingKey(m *yaml.Node, key string) bool {
	if m == nil || m.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return true
		}
	}
	return false
}
