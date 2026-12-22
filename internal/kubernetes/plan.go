package kubernetes

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"sigs.k8s.io/yaml"

	"github.com/MicroClub-USTHB/mctf-cli/internal/build"
	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
	"github.com/MicroClub-USTHB/mctf-cli/internal/validate"
)

// Options narrows the planning to specific categories or slugs.
type Options struct {
	CategoryFilter string
	SlugFilter     string
	// ImageTag pins registry images to an immutable tag (the git SHA
	// `mctf build --push` pushed). Empty falls back to "latest".
	ImageTag string
}

// KubeUnit holds everything needed to generate K8s manifests for one
// service-archetype challenge.
type KubeUnit struct {
	Challenge    string // <category>/<slug>
	Category     string
	Slug         string
	Name         string // mctf-<event>-<cat>-<slug> — K8s resource name prefix
	Namespace    string
	Image        string
	InternalPort int
	NodePort     int // NodePort derived from deploy.port (TCP only), see validate.NodePortFor
	Subdomain    string
	Domain       string
	IngressClass string
	NoSSL        bool
	TCP          bool
	Resources    *challenge.Resources
	Healthcheck  *challenge.Healthcheck
	SecurityOpts *challenge.SecurityOpts
}

// Plan builds KubeUnits for every deployable, service-archetype challenge
// after applying filters. cfg.Deploy.Mode must be "kubernetes".
func Plan(cfg *config.Config, challs []*challenge.Challenge, opts Options) ([]KubeUnit, error) {
	if cfg == nil {
		return nil, fmt.Errorf("nil config")
	}
	if cfg.Deploy == nil || cfg.Deploy.Mode != "kubernetes" {
		return nil, fmt.Errorf("deploy.mode must be 'kubernetes' for kubernetes.Plan")
	}

	ns := "default"
	ingressClass := ""
	if k := cfg.Deploy.Kubernetes; k != nil {
		if k.Namespace != "" {
			ns = k.Namespace
		}
		ingressClass = k.IngressClass
	}

	registry := ""
	if cfg.Registry != nil {
		registry = strings.TrimRight(cfg.Registry.URL, "/")
	}

	var out []KubeUnit
	seenNodePort := map[int]string{}
	seenName := map[string]string{}
	for _, c := range challs {
		if !c.Manifest.Challenge.NeedDeploy {
			continue
		}
		if c.Archetype == challenge.ArchetypeInstanced {
			continue
		}
		if opts.CategoryFilter != "" && c.CategoryDir != opts.CategoryFilter {
			continue
		}
		if opts.SlugFilter != "" && c.Slug != opts.SlugFilter {
			continue
		}
		d := c.Manifest.Deploy
		if d == nil {
			return nil, fmt.Errorf("%s/%s: need_deploy=true but no deploy block", c.CategoryDir, c.Slug)
		}
		if d.InternalPort == nil || *d.InternalPort == 0 {
			return nil, fmt.Errorf("%s/%s: deploy.internal_port required for kubernetes mode", c.CategoryDir, c.Slug)
		}

		image, err := resolveImage(c, cfg, registry, opts.ImageTag)
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", c.CategoryDir, c.Slug, err)
		}

		name := validate.K8sResourceName(cfg.Event.Slug, c.CategoryDir, c.Slug)
		if err := validate.CheckK8sName(name); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", c.CategoryDir, c.Slug, err)
		}

		if other, dup := seenName[name]; dup {
			return nil, fmt.Errorf("%s/%s: resource name %q is already used by %s", c.CategoryDir, c.Slug, name, other)
		}
		seenName[name] = c.CategoryDir + "/" + c.Slug

		var nodePort int
		if d.TCP {
			if d.Port == nil || *d.Port <= 0 {
				return nil, fmt.Errorf("%s/%s: tcp challenge requires deploy.port", c.CategoryDir, c.Slug)
			}
			nodePort, err = validate.NodePortFor(cfg, c.CategoryDir, *d.Port)
			if err != nil {
				return nil, fmt.Errorf("%s/%s: %w", c.CategoryDir, c.Slug, err)
			}
			key := c.CategoryDir + "/" + c.Slug
			if other, dup := seenNodePort[nodePort]; dup {
				return nil, fmt.Errorf("%s: NodePort %d already assigned to %s (pick a different deploy.port offset within the category)", key, nodePort, other)
			}
			seenNodePort[nodePort] = key
		}
		out = append(out, KubeUnit{
			Challenge:    c.CategoryDir + "/" + c.Slug,
			Category:     c.CategoryDir,
			Slug:         c.Slug,
			Name:         name,
			Namespace:    ns,
			Image:        image,
			InternalPort: *d.InternalPort,
			NodePort:     nodePort,
			Subdomain:    d.Subdomain,
			Domain:       cfg.Event.Domain,
			IngressClass: ingressClass,
			NoSSL:        d.NoSSL,
			TCP:          d.TCP,
			Resources:    d.Resources,
			Healthcheck:  d.Healthcheck,
			SecurityOpts: d.SecurityOpts,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Challenge < out[j].Challenge })
	return out, nil
}

// composeDoc is the docker-compose subset needed to extract the image name.
type composeDoc struct {
	Services map[string]struct {
		Image string `json:"image"`
		Build any    `json:"build"`
	} `json:"services"`
}

// resolveImage returns the container image for the challenge. It first
// inspects the docker-compose.yml image: field; if absent, or if the
// service is built and a registry is configured, it falls back
// to <registry>/<event>-<cat>-<slug>:<tag> (matching mctf build naming).
// The tag is the commit SHA when known: with a fixed :latest the
// Deployment spec never changes, so a rebuilt image is never rolled out.
func resolveImage(c *challenge.Challenge, cfg *config.Config, registry, tag string) (string, error) {
	composePath := filepath.Join(c.ChallengeDir, "docker-compose.yml")
	if data, err := os.ReadFile(composePath); err == nil {
		if jsonBytes, err := yaml.YAMLToJSON(data); err == nil {
			var doc composeDoc
			if yaml.Unmarshal(jsonBytes, &doc) == nil {
				// One pod has one container here. Picking a service would
				// deploy half a challenge, or just its database.
				if len(doc.Services) > 1 {
					return "", fmt.Errorf("docker-compose.yml has %d services, but kubernetes mode runs a single container per challenge", len(doc.Services))
				}
				for _, s := range doc.Services {
					// With a registry, a built service runs the image that
					// `mctf build` pushed; its image: is only a local name.
					if s.Image != "" && (s.Build == nil || registry == "") {
						return s.Image, nil
					}
				}
			}
		}
	}

	if registry == "" {
		return "", fmt.Errorf("no image: field in docker-compose.yml and registry.url not set — cannot resolve image for kubernetes deploy")
	}
	if tag == "" {
		tag = "latest"
	}
	return build.ImageRef(registry, cfg.Event.Slug, c.CategoryDir, c.Slug, tag), nil
}

func parseSeconds(s string, def int) int {
	if s == "" {
		return def
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return def
	}
	sec := int(d.Seconds())
	if sec <= 0 {
		return 1
	}
	return sec
}
