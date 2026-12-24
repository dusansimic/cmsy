// The containers.

package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// stack is one installation from the example compose file.
type stack struct {
	Project string            `json:"project"`
	Deploy  string            `json:"deploy"`
	Env     map[string]string `json:"env"`
}

func newStack(o options) (stack, error) {
	deploy, err := filepath.Abs(o.deploy)
	if err != nil {
		return stack{}, err
	}
	// A port that is free now.
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return stack{}, err
	}
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err := errors.Join(err, listener.Close()); err != nil {
		return stack{}, err
	}
	key := make([]byte, 32)
	// It never fails.
	_, _ = rand.Read(key)
	image := os.Getenv("CMSY_IMAGE")
	if image == "" {
		image = "cmsy:dev"
	}
	return stack{
		Project: "cmsy-load-" + strings.ToLower(rand.Text()[:8]),
		Deploy:  deploy,
		// All variables of the compose files, so that the environment and
		// deploy/.env change nothing.
		Env: map[string]string{
			"CMSY_IMAGE":                 image,
			"CMSY_PORT":                  port,
			"CMSY_PUBLIC_URL":            "http://127.0.0.1:" + port,
			"CMSY_SECRET_KEY":            base64.StdEncoding.EncodeToString(key),
			"CMSY_DB_PASSWORD":           rand.Text(),
			"POSTGRES_PASSWORD":          rand.Text(),
			"S3_ACCESS_KEY":              rand.Text(),
			"S3_SECRET_KEY":              rand.Text(),
			"S3_BUCKET":                  "cmsy",
			"CMSY_TRUSTED_PROXIES":       "",
			"CMSY_MAX_UPLOAD_MB":         "100",
			"CMSY_WEBHOOK_ALLOW_PRIVATE": "false",
			"LOAD_SERVER_CPUS":           o.serverCPUs,
		},
	}, nil
}

// compose runs docker compose and returns its output.
func (s stack) compose(ctx context.Context, args ...string) (string, error) {
	all := append([]string{
		"compose", "--project-name", s.Project, "--env-file", os.DevNull,
		"--file", filepath.Join(s.Deploy, "compose.example.yml"),
		"--file", filepath.Join(s.Deploy, "compose.load.yml"),
	}, args...)
	cmd := exec.CommandContext(ctx, "docker", all...) //nolint:gosec // Arguments of this program.
	cmd.Env = os.Environ()
	for name, value := range s.Env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("docker compose %s: %w\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return string(out), nil
}

func (s stack) down() error {
	// Also after Ctrl-C.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	_, err := s.compose(ctx, "down", "--volumes")
	return err
}

// logs prints the last lines of the containers after an error.
func (s stack) logs() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := s.compose(ctx, "logs", "--no-color", "--tail", "30")
	fmt.Fprint(os.Stderr, out)
	return err
}

// address is the address of a service in the network of Docker. A published
// port would go through the proxy of Docker, which also uses CPU.
func (s stack) address(ctx context.Context, service, port string) (string, error) {
	id, err := s.compose(ctx, "ps", "--quiet", service)
	if err != nil {
		return "", err
	}
	//nolint:gosec // The ID that docker gave.
	out, err := exec.CommandContext(ctx, "docker", "inspect", "--format",
		"{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", strings.TrimSpace(id)).Output()
	if err != nil {
		return "", fmt.Errorf("find the address of %s: %w", service, err)
	}
	return net.JoinHostPort(strings.TrimSpace(string(out)), port), nil
}

var setupLink = regexp.MustCompile(`/setup#([\w-]+)`)

func (s stack) setupToken(ctx context.Context) (string, error) {
	out, err := s.compose(ctx, "logs", "--no-color", "cmsy")
	if err != nil {
		return "", err
	}
	found := setupLink.FindStringSubmatch(out)
	if found == nil {
		return "", errors.New("the log of cmsy has no setup link: is the image current?")
	}
	return found[1], nil
}

// restart restarts Postgres and cmsy, so that their caches are empty. It gives
// the time that cmsy needs to start.
func (s stack) restart(ctx context.Context) (time.Duration, error) {
	if _, err := s.compose(ctx, "stop", "cmsy"); err != nil {
		return 0, err
	}
	if _, err := s.compose(ctx, "restart", "postgres"); err != nil {
		return 0, err
	}
	if _, err := s.compose(ctx, "up", "--detach", "--wait", "postgres"); err != nil {
		return 0, err
	}
	start := time.Now()
	if _, err := s.compose(ctx, "start", "cmsy"); err != nil {
		return 0, err
	}
	address, err := s.address(ctx, "cmsy", "8080")
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/healthz", nil)
		if err != nil {
			return 0, err
		}
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = res.Body.Close()
			return time.Since(start), nil
		}
		select {
		case <-ctx.Done():
			return 0, errors.New("cmsy did not start")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// cgroup reads the numbers of a file of the control group of a container.
func (s stack) cgroup(ctx context.Context, service, file string) (map[string]int64, error) {
	out, err := s.compose(ctx, "exec", "--no-TTY", service, "cat", "/sys/fs/cgroup/"+file)
	if err != nil {
		return nil, err
	}
	values := map[string]int64{}
	for line := range strings.Lines(out) {
		name, text, found := strings.Cut(strings.TrimSpace(line), " ")
		if !found {
			name, text = "", name
		}
		if values[name], err = strconv.ParseInt(text, 10, 64); err != nil {
			return nil, fmt.Errorf("read %s: %w", file, err)
		}
	}
	return values, nil
}

// memory is the memory in MB that a container uses, without the file cache that
// the system can take back. "docker stats" shows the same.
func (s stack) memory(ctx context.Context, service string) (int64, error) {
	all, err := s.cgroup(ctx, service, "memory.current")
	if err != nil {
		return 0, err
	}
	stat, err := s.cgroup(ctx, service, "memory.stat")
	if err != nil {
		return 0, err
	}
	return (all[""] - stat["inactive_file"]) >> 20, nil
}

var services = []string{"cmsy", "postgres", "s3"}

// idle gives the CPU use of each container over the time, in percent of one
// CPU.
func (s stack) idle(ctx context.Context, d time.Duration) (map[string]float64, error) {
	out := map[string]float64{}
	used := func(sign float64) error {
		for _, service := range services {
			stat, err := s.cgroup(ctx, service, "cpu.stat")
			if err != nil {
				return err
			}
			// The reading itself takes a part of the time, the same both times.
			out[service] += sign * float64(stat["usage_usec"])
		}
		return nil
	}
	start := time.Now()
	if err := used(-1); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(d):
	}
	if err := used(1); err != nil {
		return nil, err
	}
	took := float64(time.Since(start).Microseconds())
	for service := range out {
		out[service] *= 100 / took
	}
	return out, nil
}
