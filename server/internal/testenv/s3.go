//go:build integration

package testenv

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/dusansimic/cmsy/server/internal/config"
)

const (
	versityImage = "versity/versitygw:v1.12.0"
	garageImage  = "dxflrs/garage:v2.6.0"
)

const garageConfig = `metadata_dir = "/var/lib/garage/meta"
data_dir = "/var/lib/garage/data"
db_engine = "sqlite"
replication_factor = 1
rpc_bind_addr = "[::]:3901"
rpc_public_addr = "127.0.0.1:3901"

[s3_api]
s3_region = "garage"
api_bind_addr = "[::]:3900"
`

var startVersityGW = sync.OnceValues(func() (config.S3, error) {
	cfg := config.S3{AccessKey: "cmsy-test-key", SecretKey: "cmsy-test-secret-key"}
	c, err := start(versityImage,
		testcontainers.WithCmd("--quiet", "--health", "/health", "posix", "/data"),
		testcontainers.WithEnv(map[string]string{
			"ROOT_ACCESS_KEY": cfg.AccessKey,
			"ROOT_SECRET_KEY": cfg.SecretKey,
		}),
		testcontainers.WithExposedPorts("7070/tcp"),
		// The image has no /data folder.
		testcontainers.WithTmpfs(map[string]string{"/data": ""}),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/health").WithPort("7070/tcp")),
	)
	if err != nil {
		return cfg, err
	}
	cfg.Endpoint, err = c.PortEndpoint(context.Background(), "7070/tcp", "")
	return cfg, err
})

var startGarage = sync.OnceValues(func() (config.S3, error) {
	cfg := config.S3{
		AccessKey: "GK0123456789abcdef01234567",
		SecretKey: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Region:    "garage",
		Bucket:    "cmsy-default",
	}
	c, err := start(garageImage,
		testcontainers.WithCmd("/garage", "server", "--single-node", "--default-bucket"),
		testcontainers.WithEnv(map[string]string{
			"GARAGE_RPC_SECRET":         strings.Repeat("ab", 32),
			"GARAGE_DEFAULT_ACCESS_KEY": cfg.AccessKey,
			"GARAGE_DEFAULT_SECRET_KEY": cfg.SecretKey,
			"GARAGE_DEFAULT_BUCKET":     cfg.Bucket,
		}),
		testcontainers.WithFiles(testcontainers.ContainerFile{
			Reader:            strings.NewReader(garageConfig),
			ContainerFilePath: "/etc/garage.toml",
			FileMode:          0o644,
		}),
		testcontainers.WithExposedPorts("3900/tcp"),
		// Without a key the S3 API answers 403 when it is ready.
		testcontainers.WithWaitStrategy(wait.ForHTTP("/").WithPort("3900/tcp").
			WithStatusCodeMatcher(func(status int) bool { return status == 403 })),
	)
	if err != nil {
		return cfg, err
	}
	// By default a Garage key cannot create buckets.
	code, _, err := c.Exec(context.Background(), []string{"/garage", "key", "allow", "--create-bucket", cfg.AccessKey})
	if err != nil {
		return cfg, err
	}
	if code != 0 {
		return cfg, fmt.Errorf("garage key allow: exit code %d", code)
	}
	cfg.Endpoint, err = c.PortEndpoint(context.Background(), "3900/tcp", "")
	return cfg, err
})

// VersityGW returns the settings of a VersityGW server with a new bucket name.
// The bucket does not exist yet.
func VersityGW(t testing.TB) config.S3 {
	t.Helper()
	return newBucket(t, startVersityGW)
}

// Garage is like VersityGW, for a Garage server.
func Garage(t testing.TB) config.S3 {
	t.Helper()
	return newBucket(t, startGarage)
}

func newBucket(t testing.TB, server func() (config.S3, error)) config.S3 {
	t.Helper()
	cfg, err := server()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Bucket = name("cmsy-test-")
	return cfg
}
