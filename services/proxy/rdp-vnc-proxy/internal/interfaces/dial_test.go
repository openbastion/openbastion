package interfaces

import "net"

// plainDial reaches the loopback targets of these tests; the policy is pkg/targetdial's.
var plainDial = (&net.Dialer{}).DialContext
