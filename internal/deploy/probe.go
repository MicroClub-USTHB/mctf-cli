package deploy

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// probeBudget is how long a challenge gets to answer its http or tcp
// healthcheck after its containers started.
const probeBudget = 60 * time.Second

// probeTarget describes what the unit's healthcheck probes on the deploy
// host, or "" when there is nothing to probe from there.
func probeTarget(u Unit) string {
	if u.Healthcheck == nil || u.Port == 0 {
		return ""
	}
	switch u.Healthcheck.Type {
	case "http":
		path := u.Healthcheck.Path
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		return fmt.Sprintf("http://127.0.0.1:%d%s", u.Port, path)
	case "tcp":
		return fmt.Sprintf("tcp://127.0.0.1:%d", u.Port)
	}
	return ""
}

// probeTimeout is the per-attempt limit: healthcheck.timeout, or 5s.
func probeTimeout(u Unit) time.Duration {
	if d, err := time.ParseDuration(u.Healthcheck.Timeout); err == nil && d > 0 {
		return d
	}
	return 5 * time.Second
}

// probeLocal waits until the unit's healthcheck passes on this host.
func probeLocal(ctx context.Context, u Unit) error {
	target := probeTarget(u)
	if target == "" || remoteDocker() {
		return nil
	}
	return waitForProbe(ctx, target, probeTimeout(u), probeBudget)
}

// remoteDocker reports whether DOCKER_HOST points at another machine,
// where 127.0.0.1 is not the challenge host.
func remoteDocker() bool {
	h := os.Getenv("DOCKER_HOST")
	return h != "" && !strings.HasPrefix(h, "unix://") && !strings.HasPrefix(h, "npipe://")
}

func waitForProbe(ctx context.Context, target string, timeout, budget time.Duration) error {
	ctx, cancel := context.WithTimeoutCause(ctx, budget, errProbeBudget)
	defer cancel()
	for {
		err := probeOnce(ctx, target, timeout)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			if context.Cause(ctx) != errProbeBudget {
				return ctx.Err()
			}
			return fmt.Errorf("healthcheck: %s did not answer within %s: %w", target, budget, err)
		case <-time.After(time.Second):
		}
	}
}

var errProbeBudget = fmt.Errorf("healthcheck budget spent")

func probeOnce(ctx context.Context, target string, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if addr, ok := strings.CutPrefix(target, "tcp://"); ok {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return err
		}
		return conn.Close()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	// A redirect counts as an answer; following it could leave the host.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// probeScript is probeLocal as a shell command for the remote host. An
// http check falls back to a plain connection when curl is missing.
func probeScript(u Unit) string {
	secs := int(probeTimeout(u).Seconds())
	if secs < 1 {
		secs = 1
	}
	connect := fmt.Sprintf("timeout %d bash -c ': </dev/tcp/127.0.0.1/%d' 2>/dev/null", secs, u.Port)
	check := connect
	if target := probeTarget(u); strings.HasPrefix(target, "http://") {
		check = fmt.Sprintf("if command -v curl >/dev/null 2>&1; then curl -fsS -m %d -o /dev/null %s; else %s; fi",
			secs, shellQuote(target), connect)
	}
	return fmt.Sprintf("end=$(( $(date +%%s) + %d )); until { %s; }; do [ $(date +%%s) -lt $end ] || exit 1; sleep 1; done",
		int(probeBudget.Seconds()), check)
}
