// A dedicated executable keeps the public listener independent of the ORM,
// templates, configuration, credentials and privileged operation handlers.
package main

import (
	"deploycp/internal/ingress"
	"deploycp/internal/version"
	"fmt"
	"log"
	"os"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(version.Release)
		return
	}
	// Stable compatibility probe used by installed update scripts.
	if len(os.Args) == 2 && os.Args[1] == "--self-test" {
		fmt.Println("deploycp-ingress v1.2.0")
		return
	}
	if len(os.Args) != 1 {
		log.Fatal("unexpected ingress arguments")
	}
	if err := ingress.Ingress(); err != nil {
		log.Fatal(err)
	}
}
