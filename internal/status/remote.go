package status

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// snapshot answers Inspect from one listing of everything that runs, so
// a remote status costs one connection and not one per challenge.
type snapshot map[string][]composeContainer

func (s snapshot) Inspect(_ context.Context, project, _ string) ([]composeContainer, error) {
	return s[project], nil
}

// DockerPS is the command whose output NewDockerSnapshot reads.
const DockerPS = `docker ps -a --filter label=com.docker.compose.project --format '{{.Label "com.docker.compose.project"}}|{{.Names}}|{{.State}}|{{.Image}}|{{.Status}}'`

// NewDockerSnapshot builds an Inspector from the output of DockerPS.
func NewDockerSnapshot(out []byte) (Inspector, error) {
	s := snapshot{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, "|", 5)
		if len(f) != 5 {
			return nil, fmt.Errorf("unexpected docker ps line %q", line)
		}
		s[f[0]] = append(s[f[0]], composeContainer{Name: f[1], State: f[2], Image: f[3], Status: f[4]})
	}
	return s, nil
}

// kubeSnapshot looks deployments up by resource name.
type kubeSnapshot struct {
	byName snapshot
	name   func(project string) string
}

func (k kubeSnapshot) Inspect(_ context.Context, project, _ string) ([]composeContainer, error) {
	return k.byName[k.name(project)], nil
}

// NewKubeSnapshot builds an Inspector from `kubectl get deployments -o
// json`. name maps a compose project name to the resource name.
func NewKubeSnapshot(out []byte, name func(string) string) (Inspector, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Template struct {
					Spec struct {
						Containers []struct {
							Image string `json:"image"`
						} `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
			Status struct {
				Ready int `json:"readyReplicas"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("decode kubectl output: %w", err)
	}
	s := snapshot{}
	for _, it := range list.Items {
		c := composeContainer{Name: it.Metadata.Name, State: "not ready"}
		if it.Status.Ready > 0 {
			c.State = "running"
		}
		if cs := it.Spec.Template.Spec.Containers; len(cs) > 0 {
			c.Image = cs[0].Image
		}
		s[c.Name] = []composeContainer{c}
	}
	return kubeSnapshot{byName: s, name: name}, nil
}
