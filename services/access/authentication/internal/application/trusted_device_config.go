package application

// TrustedDeviceMaxAgeSeconds is the cookie lifetime advertised only to the Gateway over mTLS.
func (s *AuthenticationService) TrustedDeviceMaxAgeSeconds() int {
	return s.trustedDeviceDays * 24 * 60 * 60
}
