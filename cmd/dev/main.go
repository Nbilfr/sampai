// Command dev runs Sampai with its own PostgreSQL, for machines without
// Docker. Data stays in .data.
package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	embedded "github.com/fergusstrange/embedded-postgres"
)

const (
	port = 5444
	// Protects nothing but local test data.
	masterKey = "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "dev:", err)
		os.Exit(1)
	}
}

func run() error {
	dir, err := filepath.Abs(".data")
	if err != nil {
		return err
	}
	bin := filepath.Join(dir, "sampai.exe") // the suffix does no harm elsewhere
	build := exec.Command("go", "build", "-o", bin, "./cmd/sampai")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return err
	}
	pg := embedded.NewDatabase(embedded.DefaultConfig().Version(embedded.V17).Port(port).
		RuntimePath(filepath.Join(dir, "run")).DataPath(filepath.Join(dir, "postgres")))
	// A run that was killed may leave its database behind; carry on with that
	// one unless it is on its way out too.
	if !(listening() && func() bool { time.Sleep(2 * time.Second); return listening() }()) {
		if err := pg.Start(); err != nil {
			return err
		}
		defer pg.Stop()
	}

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	cmd := exec.Command(bin, "all")
	cmd.Env = append([]string{
		fmt.Sprintf("DATABASE_URL=postgres://postgres:postgres@127.0.0.1:%d/postgres?sslmode=disable", port),
		"MASTER_KEY=" + masterKey,
		"ALLOW_PRIVATE_TARGETS=true", // receivers on localhost
	}, os.Environ()...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-interrupt:
		return <-done // the child gets the same signal from the console
	}
}

func listening() bool {
	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err == nil {
		c.Close()
	}
	return err == nil
}
