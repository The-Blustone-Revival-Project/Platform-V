// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	path := flag.String("out", ".secrets/accounts.key", "new development storage-key file")
	flag.Parse()
	if err := os.MkdirAll(filepath.Dir(*path), 0700); err != nil {
		panic("cannot create key directory")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("entropy unavailable")
	}
	f, err := os.OpenFile(*path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		panic("refusing to replace storage key")
	}
	defer f.Close()
	if os.Geteuid() == 0 {
		if err = f.Chown(65532, 65532); err != nil {
			panic("key ownership failed")
		}
	}
	if _, err = f.Write(raw[:]); err != nil {
		panic("key write failed")
	}
	fmt.Println("Development account storage key created; preserve it with the database backup.")
}
