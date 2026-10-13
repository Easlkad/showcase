// Command labcheck gives an image built from another repository the same
// -healthcheck and -netcheck modes the showcase binaries have. The jobradar
// demo image runs jobradar's own binary; labcheck sits next to it so that
// repository needs no showcase-specific code. Distroless images have no
// shell or curl, so Docker's HEALTHCHECK and the isolation test call it.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/Easlkad/showcase/internal/health"
	"github.com/Easlkad/showcase/internal/netcheck"
)

func main() {
	addr := flag.String("addr", ":8080", "address of the server to probe")
	healthcheck := flag.Bool("healthcheck", false, "probe the server's /healthz and exit (for Docker HEALTHCHECK)")
	isolation := flag.Bool("netcheck", false, "try to reach the home network and the internet, report what is reachable, and exit (0 = isolated)")
	flag.Parse()

	switch {
	case *healthcheck:
		os.Exit(health.Probe(*addr, os.Stderr))
	case *isolation:
		os.Exit(netcheck.Run(os.Stdout, flag.Args()))
	}
	fmt.Fprintln(os.Stderr, "usage: labcheck -healthcheck [-addr :8080] | -netcheck [host:port ...]")
	os.Exit(2)
}
