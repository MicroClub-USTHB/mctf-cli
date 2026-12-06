package deploy

import (
	"fmt"
	"os"
	"path/filepath"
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
//     registry-pinned image is injected with an immutable literal tag
//     (u.ImageTag).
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

	rootMap := node.Content[0]
	for i := 0; i < len(rootMap.Content); i += 2 {
		key := rootMap.Content[i]
		val := rootMap.Content[i+1]
		if key.Value == "services" && val.Kind == yaml.MappingNode {
			// Iterate over all services
			for j := 0; j < len(val.Content); j += 2 {
				// serviceKey := val.Content[j]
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
					fullImage = build.ImageRef(registryURL, u.EventSlug, u.Category, u.Slug, tag)
				} else {
					imageName := strings.TrimPrefix(u.ProjectName, "mctf-")
					fullImage = build.ImageRef(registryURL, imageName, "", "", tag)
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
