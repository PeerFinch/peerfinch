// Queue fixture for first-handoff.mjs. Only record the addressed thread and cue.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	args := os.Args[1:]
	if len(args) == 2 && args[0] == "queue" && args[1] == "--help" {
		fmt.Println("--thread --message")
		return
	}
	if len(args) != 5 || args[0] != "queue" || args[1] != "--thread" || args[3] != "--message" {
		os.Exit(2)
	}
	exe, err := os.Executable()
	if err != nil {
		os.Exit(3)
	}
	log, err := os.OpenFile(filepath.Join(filepath.Dir(exe), "cues.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		os.Exit(4)
	}
	err = json.NewEncoder(log).Encode([]string{args[2], args[4]})
	if log.Close() != nil || err != nil {
		os.Exit(5)
	}
}
