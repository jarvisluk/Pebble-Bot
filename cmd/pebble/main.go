package main

import (
	"bot-hub/internal/cli"
	"bot-hub/internal/protocol"
	"log"
	"os"
)

func main() {
	if os.Getenv("PEBBLE_PRINT_STAMP") == "1" {
		_, _ = os.Stdout.WriteString(protocol.EmbeddedVersionStamp + "\n")
		return
	}
	log.SetFlags(log.Ltime | log.Lmsgprefix)
	cli.Main(os.Args[1:])
}
