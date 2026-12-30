package main

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/orchard-suite/toolshed/internal/azure"
	"github.com/orchard-suite/toolshed/internal/list"
	"github.com/orchard-suite/toolshed/internal/ports/registry"
	"github.com/orchard-suite/toolshed/reader/keep"
)

// listCommand builds, signs, or pushes the list Tender keeps machines by.
func listCommand(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch {
	case len(args) == 4 && args[0] == "build":
		s := loadShed(args[1], stderr)
		if s == nil {
			return 1
		}
		var b list.Built
		if b, err = list.Build(s, args[2], args[3], time.Now()); err == nil {
			for _, id := range b.Without {
				fmt.Fprintf(stdout, "left out %s: its files were not laid out, so Tender does not keep it\n", id)
			}
			fmt.Fprintf(stdout, "%s: %d tools, serial %d\n", args[3], len(b.List.Tools), b.List.Serial)
		}
	case len(args) >= 2 && args[0] == "sign":
		err = signList(ctx, args[1], args[2:], stderr)
	case len(args) == 3 && args[0] == "push":
		var d string
		if d, err = registry.Push(ctx, args[1], args[2]); err == nil {
			fmt.Fprintf(stdout, "%s@%s\n", args[2], d)
		}
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func signList(ctx context.Context, dir string, args []string, stderr io.Writer) error {
	flags := flag.NewFlagSet("list sign", flag.ContinueOnError)
	flags.SetOutput(stderr)
	vault := flags.String("vault-key", "", "the Key Vault key's address")
	file := flags.String("key-file", "", "a private key in a PEM file")
	public := flags.String("public", "", "the public key machines hold, in a PEM file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if (*vault == "") == (*file == "") || *public == "" {
		return errors.New("list sign takes --public and one of --vault-key or --key-file")
	}
	pem, err := os.ReadFile(*public)
	if err != nil {
		return err
	}
	keys, err := keep.Keys([]string{string(pem)})
	if err != nil {
		return err
	}
	return signWith(ctx, dir, *vault, *file, keys)
}

func signWith(ctx context.Context, dir, vault, file string, keys []*ecdsa.PublicKey) error {
	if file != "" {
		sign, err := list.KeyFile(file)
		if err != nil {
			return err
		}
		return list.Sign(dir, sign, keys)
	}
	token, err := vaultToken()
	if err != nil {
		return err
	}
	return list.Sign(dir, func(digest []byte) ([]byte, error) {
		return azure.SignES256(ctx, token, vault, digest)
	}, keys)
}

// vaultToken signs in to Key Vault with VAULT_TOKEN, else the workload
// identity.
func vaultToken() (func(context.Context) (string, error), error) {
	if t := strings.TrimSpace(os.Getenv("VAULT_TOKEN")); t != "" {
		return func(context.Context) (string, error) { return t, nil }, nil
	}
	id, err := azure.FromEnv()
	if err != nil {
		return nil, errors.New("set VAULT_TOKEN, or the workload identity: " + err.Error())
	}
	return azure.Tokens(id, azure.VaultAudience), nil
}
