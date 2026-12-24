//go:build integration

package testenv

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/dusansimic/cmsy/server/internal/db"
)

const (
	postgresImage = "postgres:18"
	template      = "cmsy_template"
	// role is the login role of cmsy. It is not a superuser.
	role     = "cmsy"
	password = "cmsy-test-password"
)

type postgres struct {
	address   string
	container *testcontainers.DockerContainer
	// migrated is the error of the migrations of the template database.
	migrated error
}

// url returns the connection string of a role for one database.
func (p postgres) url(user, database string) string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     p.address,
		Path:     "/" + database,
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

// admin runs statements as the superuser.
func (p postgres) admin(ctx context.Context, statements ...string) error {
	return p.adminIn(ctx, "postgres", statements...)
}

func (p postgres) adminIn(ctx context.Context, database string, statements ...string) (err error) {
	conn, err := pgx.Connect(ctx, p.url("postgres", database))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close(ctx)) }()
	for _, statement := range statements {
		if _, err := conn.Exec(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	return nil
}

var startPostgres = sync.OnceValues(func() (postgres, error) {
	ctx := context.Background()
	c, err := start(postgresImage,
		testcontainers.WithEnv(map[string]string{"POSTGRES_PASSWORD": password}),
		testcontainers.WithExposedPorts("5432/tcp"),
		testcontainers.WithCmd("postgres", "-c", "fsync=off"),
		// The first start of the image does not listen on TCP until it is done.
		testcontainers.WithWaitStrategy(wait.ForExec([]string{"pg_isready", "-h", "127.0.0.1", "-U", "postgres"})),
	)
	if err != nil {
		return postgres{}, err
	}
	address, err := c.PortEndpoint(ctx, "5432/tcp", "")
	if err != nil {
		return postgres{}, err
	}
	p := postgres{address: address, container: c}

	err = p.admin(ctx,
		fmt.Sprintf("CREATE ROLE %s LOGIN CREATEROLE PASSWORD '%s'", role, password),
		"CREATE DATABASE "+template,
		fmt.Sprintf("GRANT CREATE ON DATABASE %s TO %s", template, role),
	)
	if err != nil {
		return postgres{}, err
	}
	database, err := db.Open(ctx, p.url(role, template))
	if err != nil {
		return postgres{}, err
	}
	defer database.Close()
	p.migrated = database.Migrate(ctx)
	return p, nil
})

// Database returns the connection string of a new database that has all
// migrations. The login role is not a superuser.
func Database(t testing.TB) string {
	t.Helper()
	if p, err := startPostgres(); err == nil && p.migrated != nil {
		t.Fatal(p.migrated)
	}
	return createDatabase(t, template)
}

// EmptyDatabase is like Database, but without migrations.
func EmptyDatabase(t testing.TB) string {
	t.Helper()
	return createDatabase(t, "template1")
}

// EmptyDatabaseForNewRole is like EmptyDatabase, for a new login role with the
// role attributes. The role gets CREATE on the database only if grantCreate is
// true.
func EmptyDatabaseForNewRole(t testing.TB, attributes string, grantCreate bool) string {
	t.Helper()
	p, err := startPostgres()
	if err != nil {
		t.Fatal(err)
	}
	user, database := name("role_"), name("test_")
	statements := []string{
		fmt.Sprintf("CREATE ROLE %s LOGIN %s PASSWORD '%s'", user, attributes, password),
		"CREATE DATABASE " + database,
	}
	if grantCreate {
		statements = append(statements, fmt.Sprintf("GRANT CREATE ON DATABASE %s TO %s", database, user))
	}
	if err := p.admin(t.Context(), statements...); err != nil {
		t.Fatal(err)
	}
	return p.url(user, database)
}

func createDatabase(t testing.TB, from string) string {
	t.Helper()
	p, err := startPostgres()
	if err != nil {
		t.Fatal(err)
	}
	database := name("test_")
	err = p.admin(t.Context(),
		fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", database, from),
		// CREATE DATABASE does not copy the rights on the template.
		fmt.Sprintf("GRANT CREATE ON DATABASE %s TO %s", database, role),
	)
	if err != nil {
		t.Fatal(err)
	}
	return p.url(role, database)
}

// SuperuserURL returns the connection string of the superuser for the database.
func SuperuserURL(t testing.TB, databaseURL string) string {
	t.Helper()
	p, err := startPostgres()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	return p.url("postgres", u.Path[1:])
}

// Superuser runs statements in the database as the superuser.
func Superuser(t testing.TB, databaseURL string, statements ...string) {
	t.Helper()
	p, err := startPostgres()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.adminIn(t.Context(), u.Path[1:], statements...); err != nil {
		t.Fatal(err)
	}
}

// DatabaseWithEncoding is like EmptyDatabase, with another encoding.
func DatabaseWithEncoding(t testing.TB, encoding string) string {
	t.Helper()
	p, err := startPostgres()
	if err != nil {
		t.Fatal(err)
	}
	database := name("test_")
	err = p.admin(t.Context(),
		fmt.Sprintf("CREATE DATABASE %s ENCODING '%s' LOCALE 'C' TEMPLATE template0", database, encoding),
		fmt.Sprintf("GRANT CREATE ON DATABASE %s TO %s", database, role),
	)
	if err != nil {
		t.Fatal(err)
	}
	return p.url(role, database)
}

// DropDatabase removes a database while it is in use.
func DropDatabase(t testing.TB, databaseURL string) {
	t.Helper()
	p, err := startPostgres()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.admin(t.Context(), "DROP DATABASE "+pgx.Identifier{u.Path[1:]}.Sanitize()+" WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
}

// BackupSchema dumps one schema of the database with pg_dump. restore removes
// the schema and makes it again from the dump with pg_restore, as an admin does
// after a loss of data.
func BackupSchema(t testing.TB, databaseURL, schema string) (restore func()) {
	t.Helper()
	p, err := startPostgres()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	database, file := u.Path[1:], "/tmp/"+name("backup_")
	run := func(command ...string) {
		t.Helper()
		code, output, err := p.container.Exec(context.Background(), command)
		if err != nil {
			t.Fatal(err)
		}
		if code != 0 {
			text, _ := io.ReadAll(output)
			t.Fatalf("%s: exit code %d: %s", command[0], code, text)
		}
	}
	run("pg_dump", "-U", "postgres", "--format=custom", "--schema="+schema, "--file="+file, database)
	return func() {
		t.Helper()
		run("psql", "-U", "postgres", "-d", database, "-v", "ON_ERROR_STOP=1",
			"-c", "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		run("pg_restore", "-U", "postgres", "-d", database, "--exit-on-error", file)
	}
}
