package providerclient

import "net"

// DefaultDialer is the dialer of the default HTTP client.
func DefaultDialer() *net.Dialer { return newDialer() }
