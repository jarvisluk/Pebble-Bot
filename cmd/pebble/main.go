package main

import (
	"bot-hub/internal/cli"
	"log"
	"os"
)

func main() {
	log.SetFlags(log.Ltime | log.Lmsgprefix)
	cli.Main(os.Args[1:])
}
