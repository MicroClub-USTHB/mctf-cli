// Package connection derives the address players use to reach a
// challenge. Every surface that shows it (CTFd, webhook and rCTF sync,
// the generated CTFd manifest, `mctf info`, `mctf status`) calls Info,
// so they cannot disagree.
package connection

import (
	"fmt"
	"strings"

	"github.com/MicroClub-USTHB/mctf-cli/internal/challenge"
	"github.com/MicroClub-USTHB/mctf-cli/internal/config"
)

// Info returns the player-facing address of a challenge, or "" when it
// has none (static challenges, or a missing domain, subdomain or port).
//
//   - instanced: instancer.url, else https://instancer.<domain>
//   - TCP service: nc <subdomain>.<domain> <port>
//   - HTTP service behind an ingress (Traefik in docker/ssh mode, or
//     kubernetes): https://<subdomain>.<domain> (http:// when no_ssl)
//   - HTTP service without an ingress: http://<subdomain>.<domain>:<port>,
//     the published port, which serves plain HTTP
func Info(cfg *config.Config, c *challenge.Challenge) string {
	if cfg == nil || c == nil || !c.Manifest.Challenge.NeedDeploy || c.Manifest.Deploy == nil {
		return ""
	}
	domain := strings.TrimSpace(cfg.Event.Domain)
	if c.Archetype == challenge.ArchetypeInstanced {
		if cfg.Instancer != nil && cfg.Instancer.URL != "" {
			return cfg.Instancer.URL
		}
		if domain != "" {
			return "https://instancer." + domain
		}
		return ""
	}
	if c.Archetype != challenge.ArchetypeService {
		return ""
	}
	d := c.Manifest.Deploy
	if domain == "" || d.Subdomain == "" {
		return ""
	}
	host := d.Subdomain + "." + domain
	port := 0
	if d.Port != nil {
		port = *d.Port
	}
	if d.TCP {
		if port == 0 {
			return ""
		}
		return fmt.Sprintf("nc %s %d", host, port)
	}
	if routedByIngress(cfg) {
		if d.NoSSL {
			return "http://" + host
		}
		return "https://" + host
	}
	if port == 0 {
		return ""
	}
	return fmt.Sprintf("http://%s:%d", host, port)
}

func routedByIngress(cfg *config.Config) bool {
	if cfg.TraefikIngress() {
		return true
	}
	return cfg.Deploy != nil && cfg.Deploy.Mode == "kubernetes"
}
