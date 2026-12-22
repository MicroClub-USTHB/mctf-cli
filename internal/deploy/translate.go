package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/MicroClub-USTHB/mctf-cli/internal/build"
	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
)

// TranslateCompose reads the docker-compose.yml file from the unit's
// Cwd and writes docker-compose.mctf.yml in the same directory. For
// every service the challenge builds itself (it has a 'build' section):
//
//   - the manifest's deploy.resources are added as cpus / mem_limit /
//     pids_limit, unless the service already sets them;
//   - when registryURL is set, the build section is removed and the
//     registry-pinned image that 'mctf build' pushed for that service is
//     injected with an immutable literal tag (u.ImageTag);
//   - a 'cmd' deploy.healthcheck becomes the compose healthcheck of the
//     main service, unless its compose entry already has one.
//
// With an empty registryURL the services keep their build sections, so
// simple (no-registry) deploys still build locally but run with limits.
//
// The tag is written literally (e.g. :a1b2c3d), not as a ${IMAGE_TAG}
// variable, so the generated file is a self-contained, reproducible
// record of exactly what is deployed — which is what makes deterministic
// deploys and rollback work. When u.ImageTag is empty the tag falls back
// to "latest".
func TranslateCompose(u Unit, registryURL string) error {
	tag := u.ImageTag
	if tag == "" {
		tag = "latest"
	}
	raw, err := os.ReadFile(u.ComposeFile)
	if err != nil {
		return fmt.Errorf("read compose file: %w", err)
	}

	var node yaml.Node
	if err := yaml.Unmarshal(raw, &node); err != nil {
		return fmt.Errorf("parse compose file: %w", err)
	}

	if len(node.Content) == 0 || node.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("invalid compose file: root must be a mapping")
	}

	builds, err := challenge.ReadComposeBuilds(u.ComposeFile)
	if err != nil {
		return err
	}
	suffix := map[string]string{} // service -> image suffix
	mainService := ""
	for i, b := range builds {
		for _, s := range b.Services {
			suffix[s] = b.Suffix
		}
		if i == 0 {
			mainService = b.Services[0]
		}
	}

	rootMap := node.Content[0]
	for i := 0; i < len(rootMap.Content); i += 2 {
		key := rootMap.Content[i]
		val := rootMap.Content[i+1]
		if key.Value == "services" && val.Kind == yaml.MappingNode {
			// Iterate over all services
			for j := 0; j < len(val.Content); j += 2 {
				service := val.Content[j].Value
				serviceMap := val.Content[j+1]
				if serviceMap.Kind != yaml.MappingNode {
					continue
				}

				// Check if this service defines a 'build' section
				hasBuild := false
				for k := 0; k < len(serviceMap.Content); k += 2 {
					if serviceMap.Content[k].Value == "build" {
						hasBuild = true
						break
					}
				}
				if !hasBuild {
					// Leave third-party services (e.g. databases) untouched
					continue
				}

				challenge.AppendComposeLimits(serviceMap,
					challenge.MissingComposeLimits(serviceMap, u.Resources.ComposeLimits()))
				if service == mainService {
					addCmdHealthcheck(serviceMap, u.Healthcheck)
				}
				if registryURL == "" {
					continue
				}

				var newServiceContent []*yaml.Node
				for k := 0; k < len(serviceMap.Content); k += 2 {
					sKey := serviceMap.Content[k]
					sVal := serviceMap.Content[k+1]
					if sKey.Value == "build" || sKey.Value == "image" {
						// Strip build and any existing image to avoid duplicate keys
						continue
					}
					newServiceContent = append(newServiceContent, sKey, sVal)
				}

				// Inject image: <registryURL>/<event>-<cat>-<slug>:<tag>
				// Uses build.ImageRef as the single canonical source of truth.
				var fullImage string
				if u.EventSlug != "" && u.Category != "" && u.Slug != "" {
					fullImage = build.ImageRef(registryURL, u.EventSlug, u.Category, build.ServiceSlug(u.Slug, suffix[service]), tag)
				} else {
					imageName := strings.TrimPrefix(u.ProjectName, "mctf-")
					fullImage = build.ImageRef(registryURL, build.ServiceSlug(imageName, suffix[service]), "", "", tag)
				}
				imageNode := &yaml.Node{
					Kind:  yaml.ScalarNode,
					Value: fullImage,
				}
				imageKey := &yaml.Node{
					Kind:  yaml.ScalarNode,
					Value: "image",
				}
				newServiceContent = append(newServiceContent, imageKey, imageNode)
				serviceMap.Content = newServiceContent
			}
			break
		}
	}

	outBytes, err := yaml.Marshal(&node)
	if err != nil {
		return fmt.Errorf("marshal modified compose file: %w", err)
	}

	outFile := filepath.Join(u.Cwd, "docker-compose.mctf.yml")
	if err := os.WriteFile(outFile, outBytes, 0644); err != nil {
		return fmt.Errorf("write mctf compose file: %w", err)
	}

	return nil
}

// addCmdHealthcheck writes a type: cmd healthcheck into a service that
// has none. The http and tcp types are probed from the host instead
// (see Probe): the image may ship no curl or nc to run them with.
func addCmdHealthcheck(service *yaml.Node, h *challenge.Healthcheck) {
	if h == nil || h.Type != "cmd" || len(h.Cmd) == 0 || challenge.HasMappingKey(service, "healthcheck") {
		return
	}
	str := func(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }
	test := &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{str("CMD")}}
	for _, a := range h.Cmd {
		// Compose would otherwise expand $VAR on the host.
		test.Content = append(test.Content, str(strings.ReplaceAll(a, "$", "$$")))
	}
	hc := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{str("test"), test}}
	if h.Interval != "" {
		hc.Content = append(hc.Content, str("interval"), str(h.Interval))
	}
	if h.Timeout != "" {
		hc.Content = append(hc.Content, str("timeout"), str(h.Timeout))
	}
	if h.Retries > 0 {
		hc.Content = append(hc.Content, str("retries"),
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(h.Retries)})
	}
	service.Content = append(service.Content, str("healthcheck"), hc)
}
