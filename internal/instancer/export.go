package instancer

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
)

// Export writes one challenge in the layout mctf-instancer loads:
// <root>/<id>/instance.toml and <root>/<id>/challenge/. The solution is
// never copied. deploy.resources is written into the compose file, which
// is where the instancer reads limits.
func Export(root, id string, toml []byte, c *challenge.Challenge) error {
	dst := filepath.Join(root, id)
	compose, err := limitedCompose(filepath.Join(c.ChallengeDir, "docker-compose.yml"), c)
	if err != nil {
		return err
	}
	// Files removed from the event must not survive in the export.
	if err := os.RemoveAll(filepath.Join(dst, "challenge")); err != nil {
		return err
	}
	if err := copyDir(c.ChallengeDir, filepath.Join(dst, "challenge")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dst, "challenge", "docker-compose.yml"), compose, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dst, "instance.toml"), toml, 0o644)
}

func limitedCompose(path string, c *challenge.Challenge) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	limits := c.Manifest.Deploy.Resources.ComposeLimits()
	if len(limits) == 0 {
		return data, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(doc.Content) == 0 {
		return data, nil
	}
	services := challenge.MappingValue(doc.Content[0], "services")
	if services == nil {
		return data, nil
	}
	for i := 1; i < len(services.Content); i += 2 {
		if s := services.Content[i]; challenge.IsBuiltService(s) {
			challenge.AppendComposeLimits(s, challenge.MissingComposeLimits(s, limits))
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	return out.Bytes(), enc.Close()
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}
