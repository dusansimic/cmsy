// Command loadtest measures cmsy with many tenants and many entries. It starts
// its own containers from deploy/compose.example.yml, makes the data, measures,
// prints tables and removes everything. It ends with an error if a list request
// is over its limit (95th percentile): 50 ms, and 150 ms for 100 entries with
// the full text.
//
// Run it with "mise run test:load". It is not a part of CI: the speed of the
// runners differs too much for a fixed limit.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// The largest 95th percentile of a list request.
const (
	// goal is the goal of cmsy, for a list of the default size: 20 entries.
	goal = 50 * time.Millisecond
	// longGoal is for 100 entries with the full text, which are 0.8 MB of
	// JSON. It finds a large loss of speed.
	longGoal = 150 * time.Millisecond
	// noLimit is for requests that are not lists.
	noLimit = time.Duration(0)
)

type options struct {
	tenants, entries, samples, rate int
	state, serverCPUs, deploy       string
}

func main() {
	var o options
	flag.IntVar(&o.tenants, "tenants", 300, "number of tenants")
	flag.IntVar(&o.entries, "entries", 10_000, "entries of the large type of the first tenant")
	flag.IntVar(&o.samples, "samples", 60, "requests of each kind")
	flag.IntVar(&o.rate, "rate", 200, "requests each second of the mixed load")
	flag.StringVar(&o.state, "state", "", "keep the containers and write their data to this file; "+
		"a later run with the file uses them again")
	flag.StringVar(&o.serverCPUs, "server-cpus", "", "the CPUs of the containers, for example 0-7")
	flag.StringVar(&o.deploy, "deploy", "../deploy", "the folder with the compose files")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, o)
	stop()
	if err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, o options) (err error) {
	if o.serverCPUs == "" {
		return errors.New("-server-cpus is missing: use mise run test:load")
	}
	if o.tenants < 30 || o.entries < 1000 || o.samples < 20 {
		return errors.New("the smallest test has 30 tenants, 1000 entries and 20 samples")
	}
	var s state
	saved, err := os.ReadFile(o.state)
	switch {
	case o.state != "" && err == nil:
		if err := json.Unmarshal(saved, &s); err != nil {
			return fmt.Errorf("read the state: %w", err)
		}
	case o.state == "" || errors.Is(err, fs.ErrNotExist):
		if s.Stack, err = newStack(o); err != nil {
			return err
		}
		if o.state == "" {
			defer func() { err = errors.Join(err, s.Stack.down()) }()
		} else {
			log.Printf("the containers stay: docker compose --project-name %s down --volumes", s.Stack.Project)
		}
		start := time.Now()
		if err := s.make(ctx, o); err != nil {
			return errors.Join(fmt.Errorf("make the data: %w", err), s.Stack.logs())
		}
		log.Printf("the data is there after %s", time.Since(start).Round(time.Second))
		if o.state != "" {
			body, err := json.Marshal(&s)
			if err != nil {
				return err
			}
			if err := os.WriteFile(o.state, body, 0o600); err != nil {
				return err
			}
		}
	default:
		return err
	}
	return measure(ctx, o, &s)
}
