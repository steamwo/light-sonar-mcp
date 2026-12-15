package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/steamwo/light-sonar-mcp/internal/mcpserver"
)

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Printf("light-sonar-mcp %s\n", mcpserver.Version)
		return
	}
	if err := mcpserver.New().Run(context.Background()); err != nil {
		log.Printf("light-sonar-mcp: %v", err)
		os.Exit(1)
	}
}
