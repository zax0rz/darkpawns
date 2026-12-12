// Command dp-observer-grant provisions one revocable bearer for an operator.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/zax0rz/darkpawns/pkg/observer"
)

func main() {
	var g observer.Grant
	dir := flag.String("dir", "", "private directory (0700)")
	players := flag.String("players", "", "comma-separated Name:ID pairs, exact spelling")
	ttl := flag.Duration("ttl", 8*time.Hour, "grant lifetime")
	flag.BoolVar(&g.Rights.Roster, "roster", true, "list granted sessions")
	flag.BoolVar(&g.Rights.Live, "live", true, "read live events")
	flag.BoolVar(&g.Rights.History, "history", false, "read retained events")
	flag.BoolVar(&g.Rights.Export, "export", false, "permit offline recording and interval export")
	flag.Parse()
	if *dir == "" || *ttl <= 0 {
		flag.Usage()
		os.Exit(2)
	}
	if g.Rights.Export && !g.Rights.History {
		log.Fatal("add -history to issue an export grant")
	}
	g.Players = map[string]int{}
	for p := range strings.SplitSeq(*players, ",") {
		name, n, _ := strings.Cut(p, ":")
		id, err := strconv.Atoi(n)
		if err != nil {
			log.Fatal("use -players Name:ID")
		}
		g.Players[name] = id
	}
	var token [32]byte
	rand.Read(token[:])
	secret := hex.EncodeToString(token[:])
	g.Hash = observer.Digest(secret)
	g.Expires = time.Now().UTC().Add(*ttl)
	if err := g.Validate(); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*dir, 0o700); err != nil {
		log.Fatal(err)
	}
	if info, err := os.Stat(*dir); err != nil || info.Mode().Perm()&0o077 != 0 {
		log.Fatal("use a private directory")
	}
	path := filepath.Join(*dir, g.Hash[:16]+".json")
	f, err := os.CreateTemp(*dir, ".grant-")
	if err != nil {
		log.Fatal(err)
	}
	if err = json.NewEncoder(f).Encode(g); err != nil {
		log.Fatal(err)
	}
	if err = f.Close(); err != nil {
		log.Fatal(err)
	}
	if err = os.Rename(f.Name(), path); err != nil {
		log.Fatal(err)
	}
	fmt.Fprintln(os.Stderr, "Revoke by removing", path, "· expires", g.Expires)
	fmt.Println(secret)
}
