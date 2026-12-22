package challenge

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ComposeBuild is one image a challenge's compose file builds.
type ComposeBuild struct {
	// Services are the compose services that run the image, sorted.
	Services []string
	// Suffix distinguishes the image from the challenge's main one: ""
	// for the main image, else the service name as an OCI name part.
	Suffix     string
	Context    string // absolute path
	Dockerfile string // absolute path
	Target     string
	Args       []string // KEY=VALUE (or KEY), in file order
}

func (b ComposeBuild) ident() string {
	return strings.Join(append([]string{b.Context, b.Dockerfile, b.Target}, b.Args...), "\x00")
}

// ReadComposeBuilds returns the images built by the compose file at
// path, main image first. Services with the same build share one entry.
//
// The main image is the one built from the challenge's own Dockerfile,
// or the first by service name when no service uses it. It keeps the
// plain <event>-<category>-<slug> name.
func ReadComposeBuilds(path string) ([]ComposeBuild, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read compose file: %w", err)
	}
	var doc struct {
		Services map[string]struct {
			Build yaml.Node `yaml:"build"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse compose file %s: %w", path, err)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(doc.Services))
	for n := range doc.Services {
		names = append(names, n)
	}
	sort.Strings(names)

	var out []ComposeBuild
	index := map[string]int{}
	for _, n := range names {
		node := doc.Services[n].Build
		if node.IsZero() {
			continue
		}
		b, err := parseBuild(dir, &node)
		if err != nil {
			return nil, fmt.Errorf("%s: service %s: %w", path, n, err)
		}
		if i, ok := index[b.ident()]; ok {
			out[i].Services = append(out[i].Services, n)
			continue
		}
		b.Services = []string{n}
		index[b.ident()] = len(out)
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil, nil
	}

	main := 0
	for i, b := range out {
		if b.Context == dir && b.Dockerfile == filepath.Join(dir, "Dockerfile") {
			main = i
			break
		}
	}
	out[0], out[main] = out[main], out[0]
	seen := map[string]string{}
	for i := 1; i < len(out); i++ {
		s := imageNamePart(out[i].Services[0])
		if other, dup := seen[s]; dup || s == "" {
			return nil, fmt.Errorf("%s: services %q and %q need distinct image names, rename one", path, other, out[i].Services[0])
		}
		seen[s] = out[i].Services[0]
		out[i].Suffix = s
	}
	return out, nil
}

// parseBuild decodes compose's short (a context path) or long build form.
func parseBuild(dir string, node *yaml.Node) (ComposeBuild, error) {
	var long struct {
		Context    string    `yaml:"context"`
		Dockerfile string    `yaml:"dockerfile"`
		Target     string    `yaml:"target"`
		Args       yaml.Node `yaml:"args"`
	}
	if node.Kind == yaml.ScalarNode {
		long.Context = node.Value
	} else if err := node.Decode(&long); err != nil {
		return ComposeBuild{}, fmt.Errorf("build: %w", err)
	}
	if long.Context == "" {
		long.Context = "."
	}
	if strings.Contains(long.Context, "://") {
		return ComposeBuild{}, fmt.Errorf("build: remote context %q is not supported", long.Context)
	}
	if long.Dockerfile == "" {
		long.Dockerfile = "Dockerfile"
	}
	b := ComposeBuild{Context: absFrom(dir, long.Context), Target: long.Target}
	b.Dockerfile = absFrom(b.Context, long.Dockerfile)

	switch long.Args.Kind {
	case yaml.SequenceNode:
		for _, a := range long.Args.Content {
			b.Args = append(b.Args, a.Value)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(long.Args.Content); i += 2 {
			k, v := long.Args.Content[i].Value, long.Args.Content[i+1]
			if v.Tag == "!!null" {
				b.Args = append(b.Args, k) // taken from the environment
				continue
			}
			b.Args = append(b.Args, k+"="+v.Value)
		}
	}
	return b, nil
}

func absFrom(dir, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(dir, p)
}

var reNotImageName = regexp.MustCompile(`[^a-z0-9]+`)

func imageNamePart(service string) string {
	return strings.Trim(reNotImageName.ReplaceAllString(strings.ToLower(service), "-"), "-")
}
