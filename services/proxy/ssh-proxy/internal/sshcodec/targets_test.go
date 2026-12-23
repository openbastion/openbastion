package sshcodec_test

import (
	"time"

	"github.com/openbastion/openbastion/pkg/targetdial"
)

// loopbackTargets lets the proxies of these tests reach their targets, all on the loopback.
var loopbackTargets = func() *targetdial.Dialer {
	policy, err := targetdial.ParsePolicy("127.0.0.0/8,::1/128", "")
	if err != nil {
		panic(err)
	}
	return &targetdial.Dialer{Policy: policy, Timeout: 5 * time.Second}
}()
