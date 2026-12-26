package runner

import (
	"errors"
	"net"
	"os"
	"time"
)

// Antigravity sets the same agent marker with and without its sandbox.
// Only change Gradle's launch when the OS denies local connections.
func antigravitySandbox() bool {
	if os.Getenv("ANTIGRAVITY_AGENT") != "1" {
		return false
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.Is(err, os.ErrPermission)
	}
	defer listener.Close()
	conn, err := net.DialTimeout("tcp4", listener.Addr().String(), 250*time.Millisecond)
	if err != nil {
		return errors.Is(err, os.ErrPermission)
	}
	conn.Close()
	return false
}
