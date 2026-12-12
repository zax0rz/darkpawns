// Command observer-openapi exports the optional observer contract offline.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/zax0rz/darkpawns/pkg/observer"
)

func main() {
	if err := json.NewEncoder(os.Stdout).Encode(observer.OpenAPI()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
