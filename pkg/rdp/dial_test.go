package rdp

import "net"

// plainDial reaches the loopback targets of these tests; the policy is pkg/targetdial's.
var plainDial DialFunc = (&net.Dialer{}).DialContext
