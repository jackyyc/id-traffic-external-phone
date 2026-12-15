package main

import "fmt"

func bootCLI(command string, args []string) int {
	if command == "status" && len(args) == 0 {
		fmt.Println("AUTOSTART blocked idle none authority - idle -")
		return 0
	}
	return 3
}
