//go:build e2e

// End-to-end per-team instance test: build and spawn the sample event's
// instanced pwn challenge (pwn/baby-overflow, an x86-64 binary behind
// redpwn/jail) through the local instancer, talk to it over TCP, then
// destroy it. It covers the instancer's compose override (dedicated
// network + resource limits) and the jail runtime, which needs a native
// linux/amd64 docker host: elsewhere the test is skipped.

package e2e

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	instCategory = "pwn"
	instSlug     = "baby-overflow"
	instPort     = 31337 // pinned with --host-port-range so the test knows it
)

func TestE2E_InstancedJail(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		t.Skip("redpwn/jail needs a native linux/amd64 docker host (seccomp is unavailable under emulation)")
	}
	requireBin(t, "git")
	requireBin(t, "docker")
	requireDockerDaemon(t)
	requireCompose(t)
	requirePortFree(t, instPort)

	tmp := t.TempDir()
	bin := buildMCTF(t, tmp)
	event := copySampleEvent(t, tmp)
	useLocalInstancer(t, event)
	gitInitCommit(t, event)

	mctf := func(t *testing.T, args ...string) string {
		t.Helper()
		out, err := exec.Command(bin, append([]string{"-C", event}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("mctf %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}

	mctf(t, "instance", "spawn", instCategory+"/"+instSlug,
		"--team", "e2e", "--host-port-range", fmt.Sprintf("%d-%d", instPort, instPort))

	id := ""
	for _, line := range strings.Split(mctf(t, "instance", "list"), "\n") {
		if f := strings.Fields(line); len(f) > 0 && strings.HasPrefix(f[0], "mctf-inst-"+instSlug+"-e2e-") {
			id = f[0]
		}
	}
	if id == "" {
		t.Fatal("spawned instance not found in `mctf instance list`")
	}
	t.Cleanup(func() {
		_ = exec.Command(bin, "-C", event, "instance", "destroy", id).Run()
		_ = exec.Command("docker", "compose", "-p", id, "down", "-v", "--rmi", "local", "--remove-orphans").Run()
	})

	// The resource limits from the manifest reach the container.
	out, err := exec.Command("docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+id).Output()
	if err != nil || len(strings.Fields(string(out))) == 0 {
		t.Fatalf("no running container for %s: %v", id, err)
	}
	cid := strings.Fields(string(out))[0]
	mem, err := exec.Command("docker", "inspect", "-f", "{{.HostConfig.Memory}}", cid).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(mem)); got != "67108864" { // memory: 64M
		t.Errorf("container memory limit = %s, want 67108864", got)
	}

	// The jail answers: prompt, then echo of a benign name.
	reply, err := talk(fmt.Sprintf("127.0.0.1:%d", instPort), "e2e")
	if err != nil || !strings.Contains(reply, "hi, e2e") {
		logs, _ := exec.Command("docker", "logs", cid).CombinedOutput()
		state, _ := exec.Command("docker", "inspect", "-f",
			"status={{.State.Status}} restarts={{.RestartCount}} privileged={{.HostConfig.Privileged}} pids={{.HostConfig.PidsLimit}}", cid).CombinedOutput()
		t.Fatalf("challenge did not answer as expected: reply %q, err %v\ncontainer: %s\nlogs:\n%s", reply, err, state, logs)
	}

	mctf(t, "instance", "destroy", id)
}

// useLocalInstancer drops instancer.url from the copied event so spawns
// go through the built-in local instancer instead of a remote service.
func useLocalInstancer(t *testing.T, event string) {
	t.Helper()
	path := filepath.Join(event, "mctf.config.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "url:") && strings.Contains(line, "instancer") {
			continue
		}
		kept = append(kept, line)
	}
	if err := os.WriteFile(path, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// talk waits for the "name? " prompt on addr, sends name and returns
// what the service answers. It retries while the jail starts up.
func talk(addr, name string) (string, error) {
	deadline := time.Now().Add(60 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		reply, err := func() (string, error) {
			conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
			if err != nil {
				return "", err
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			r := bufio.NewReader(conn)
			prompt := make([]byte, len("name? "))
			if _, err := io.ReadFull(r, prompt); err != nil {
				return "", fmt.Errorf("read prompt: %w", err)
			}
			if string(prompt) != "name? " {
				return "", fmt.Errorf("unexpected prompt %q", prompt)
			}
			if _, err := conn.Write([]byte(name + "\n")); err != nil {
				return "", err
			}
			line, err := r.ReadString('\n')
			if err != nil && line == "" {
				return "", fmt.Errorf("read reply: %w", err)
			}
			return line, nil
		}()
		if err == nil {
			return reply, nil
		}
		lastErr = err
		time.Sleep(2 * time.Second)
	}
	return "", fmt.Errorf("%s never answered: %w", addr, lastErr)
}
