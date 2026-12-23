//go:build integration

// Package testenv starts the services of the integration tests in containers.
//
// Each test package starts each container one time. A test package that uses it
// must call Main from its TestMain function.
package testenv

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/testcontainers/testcontainers-go"
)

var (
	containersMu sync.Mutex
	containers   []testcontainers.Container
)

// Main runs the tests and then removes the containers.
func Main(m *testing.M) {
	code := m.Run()
	for _, c := range containers {
		if err := testcontainers.TerminateContainer(c); err != nil {
			fmt.Fprintln(os.Stderr, "remove test container:", err)
		}
	}
	os.Exit(code)
}

// start runs a container that lives until Main returns.
func start(image string, opts ...testcontainers.ContainerCustomizer) (*testcontainers.DockerContainer, error) {
	c, err := testcontainers.Run(context.Background(), image, opts...)
	if c != nil {
		containersMu.Lock()
		containers = append(containers, c)
		containersMu.Unlock()
	}
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", image, err)
	}
	return c, nil
}

// name returns a new name that is valid for a database and for a bucket.
func name(prefix string) string {
	return prefix + strings.ToLower(rand.Text()[:12])
}
