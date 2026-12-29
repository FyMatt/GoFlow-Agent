package main

import (
	"fmt"
	"os"
	"strings"
)

// Fake ssh client used by integration tests. It accepts the ssh_tools argument
// shape and prints deterministic device output instead of opening a socket.
func main() {
	args := os.Args[1:]
	command := ""
	if len(args) > 0 {
		command = args[len(args)-1]
	}
	switch strings.TrimSpace(command) {
	case "show vlan brief":
		fmt.Println("VLAN Name     Status    Ports")
		fmt.Println("10   USERS    active    Gi0/1, Gi0/2")
		fmt.Println("20   SERVERS  active    Gi0/3")
	case "show running-config":
		fmt.Println("hostname switch-lab")
		fmt.Println("vlan 10")
		fmt.Println(" name USERS")
	case "tail -n 20 /var/log/app.log":
		fmt.Println("2026-11-20 10:00:00 INFO service started")
	case "show firewall policy":
		fmt.Println("POLICY  SRC              DST              SERVICE  ACTION")
		fmt.Println("P1      any              10.0.0.0/24      https    allow")
		fmt.Println("P2      any              10.0.0.0/24      ssh      deny")
		fmt.Println("P3      203.0.113.0/24   10.0.0.5         https    deny")
	case "show log traffic":
		fmt.Println("2026-11-22T10:00:01Z DENY src=203.0.113.9 dst=10.0.0.5 service=https action=deny")
		fmt.Println("2026-11-22T10:00:02Z DENY src=203.0.113.9 dst=10.0.0.5 service=ssh action=deny")
		fmt.Println("2026-11-22T10:00:03Z DENY src=203.0.113.9 dst=10.0.0.6 service=ssh action=deny")
		fmt.Println("2026-11-22T10:00:04Z auth fail src=198.51.100.7 user=admin")
		fmt.Println("2026-11-22T10:00:05Z ALLOW src=10.0.0.20 dst=10.0.0.5 service=https")
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", command)
		os.Exit(1)
	}
}
