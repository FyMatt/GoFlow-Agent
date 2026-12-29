//go:build !windows

package main

import "fmt"

func listSerialPorts() ([]map[string]any, error) {
	return nil, fmt.Errorf("serial tools support Windows COM ports on this build")
}

func openSerialSession(serialConfig) (serialSession, error) {
	return nil, fmt.Errorf("serial tools support Windows COM ports on this build")
}
