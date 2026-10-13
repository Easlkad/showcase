// Package health implements the -healthcheck flag of the binaries: the
// images have no shell or curl, so Docker's HEALTHCHECK runs the binary
// itself against the server it started.
package health

import (
	"fmt"
	"io"
	"net/http"
	"time"
)

// Probe returns 0 when the server listening on addr answers /healthz with
// 200, and 1 otherwise, printing the reason to stderr.
func Probe(addr string, stderr io.Writer) int {
	host := addr
	if len(host) > 0 && host[0] == ':' {
		host = "127.0.0.1" + host
	}
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + host + "/healthz")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "status", resp.StatusCode)
		return 1
	}
	return 0
}
