// SPDX-License-Identifier: GPL-3.0-only
// export-sign generates an export-only key pair or verifies a PV export offline.
// Verification never writes account state and never imports data.
package main

import (
	"blustone-platformv/internal/exportsign"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func writeNew(path string, data []byte, mode os.FileMode) error {
	if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return errors.New("refusing to replace an existing output file")
	}
	defer f.Close()
	if _, e = f.Write(data); e != nil {
		return e
	}
	return f.Sync()
}
func readBounded(path string, limit int64) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, errors.New("input exceeds limit")
	}
	return b, nil
}
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("use keygen or verify")
	}
	switch args[0] {
	case "keygen":
		flags := flag.NewFlagSet("keygen", flag.ContinueOnError)
		privatePath := flags.String("private-key", "", "new PKCS8 PEM file")
		publicPath := flags.String("public-key", "", "new public PEM file")
		owner := flags.Int("owner", -1, "optional key owner UID/GID for a Docker service")
		if e := flags.Parse(args[1:]); e != nil {
			return e
		}
		if *privatePath == "" || *publicPath == "" || flags.NArg() != 0 {
			return errors.New("specify private-key and public-key")
		}
		a, _ := filepath.Abs(*privatePath)
		b, _ := filepath.Abs(*publicPath)
		if a == b {
			return errors.New("key paths must differ")
		}
		for _, p := range []string{*privatePath, *publicPath} {
			if _, e := os.Stat(p); !os.IsNotExist(e) {
				return errors.New("key output already exists or is inaccessible")
			}
		}
		public, private, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return e
		}
		defer clear(private)
		der, e := x509.MarshalPKCS8PrivateKey(private)
		if e != nil {
			return e
		}
		defer clear(der)
		if e = writeNew(*privatePath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0600); e != nil {
			return e
		}
		if *owner >= 0 {
			if e = os.Chown(*privatePath, *owner, *owner); e != nil {
				return errors.New("private key created but owner change failed")
			}
		}
		derPublic, e := x509.MarshalPKIXPublicKey(public)
		if e != nil {
			return e
		}
		if e = writeNew(*publicPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: derPublic}), 0644); e != nil {
			return errors.New("public-key output failed; the new private key is retained")
		}
		fmt.Println("Created export signing key:", exportsign.KeyID(public))
		return nil
	case "verify":
		flags := flag.NewFlagSet("verify", flag.ContinueOnError)
		input := flags.String("in", "", "signed ZIP or legacy JSON file")
		keyPath := flags.String("public-key", "", "separately trusted public PEM")
		issuer := flags.String("issuer", "", "optional expected PV issuer origin")
		output := flags.String("out", "", "optional new file for verified manifest or legacy JSON payload")
		if e := flags.Parse(args[1:]); e != nil {
			return e
		}
		if *input == "" || *keyPath == "" || flags.NArg() != 0 {
			return errors.New("specify in and public-key")
		}
		key, e := readBounded(*keyPath, 16<<10)
		if e != nil {
			return e
		}
		public, e := exportsign.LoadPublic(key)
		if e != nil {
			return e
		}
		data, e := readBounded(*input, exportsign.MaxPackageBytes)
		if e != nil {
			return e
		}
		var metadata exportsign.Metadata
		var payload []byte
		if len(data) >= 4 && string(data[:2]) == "PK" {
			var m exportsign.Manifest
			m, payload, e = exportsign.VerifyArchive(data, public, *issuer)
			metadata = m.Metadata
		} else {
			metadata, payload, e = exportsign.Verify(data, public, *issuer)
		}
		if e != nil {
			return e
		}
		if *output != "" {
			if e = writeNew(*output, payload, 0600); e != nil {
				return e
			}
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"valid": true, "metadata": metadata})
	default:
		return errors.New("use keygen or verify")
	}
}
func main() {
	if e := run(os.Args[1:]); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
