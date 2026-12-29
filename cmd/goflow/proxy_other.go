//go:build !windows

package main

// Non-Windows platforms use standard proxy environment variables directly.
// Leaving them unset keeps direct connections for machines without a proxy.
func applySystemProxyDefaults() {}
