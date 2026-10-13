//go:build !unix

package impactdemo

import "os/exec"

// isolate is a no-op off Unix: the demo only runs in a Linux container,
// and development builds on Windows rely on exec's default kill.
func isolate(cmd *exec.Cmd) {}
