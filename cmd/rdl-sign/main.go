// Command rdl-sign makes the key pair that release checksum files are
// signed with, signs SHA256SUMS.txt in the release workflow and checks a
// signature. It uses only Go's standard library (ed25519).
//
//	rdl-sign keygen -private rdl-signing.key -public rdl-signing.pub
//	    Makes a new key pair. The private key goes only into the file (never
//	    printed); the public key is printed and written to -public.
//	rdl-sign sign SHA256SUMS.txt
//	    Reads the private key from $RDL_SIGNING_KEY and writes SHA256SUMS.txt.sig.
//	rdl-sign verify [-public KEY] SHA256SUMS.txt
//	    Checks SHA256SUMS.txt.sig, by default against the key built into rdl.
//	rdl-sign haskey
//	    Exits 0 when rdl has a public key built in, 1 when it has none.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/lintlabbuild/lint-rdl/internal/update"
)

const usage = `usage:
  rdl-sign keygen -private FILE -public FILE
  rdl-sign sign FILE            (private key in $RDL_SIGNING_KEY)
  rdl-sign verify [-public KEY] FILE
  rdl-sign haskey`

func main() {
	code, err := run(os.Args[1:], os.Stdout, os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "rdl-sign:", err)
	}
	os.Exit(code)
}

func run(args []string, out io.Writer, getenv func(string) string) (int, error) {
	if len(args) == 0 {
		return 2, errors.New(usage)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	switch args[0] {
	case "keygen":
		priv := fs.String("private", "", "")
		pub := fs.String("public", "", "")
		if err := fs.Parse(args[1:]); err != nil || *priv == "" || *pub == "" || fs.NArg() != 0 {
			return 2, errors.New(usage)
		}
		return keygen(*priv, *pub, out)
	case "sign":
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
			return 2, errors.New(usage)
		}
		key := getenv("RDL_SIGNING_KEY")
		if key == "" {
			return 1, errors.New("RDL_SIGNING_KEY is not set")
		}
		priv, err := update.ParsePrivateKey(key)
		if err != nil {
			return 1, fmt.Errorf("RDL_SIGNING_KEY: %v", err)
		}
		data, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return 1, err
		}
		if err := os.WriteFile(fs.Arg(0)+".sig", []byte(update.SignSums(priv, data)), 0o644); err != nil {
			return 1, err
		}
		fmt.Fprintf(out, "signed %s with public key %s\n", fs.Arg(0), base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)))
		return 0, nil
	case "verify":
		key := fs.String("public", update.SigningPublicKey, "")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
			return 2, errors.New(usage)
		}
		if *key == "" {
			return 1, errors.New("no public key: rdl has none built in and -public was not given")
		}
		pub, err := update.ParsePublicKey(*key)
		if err != nil {
			return 1, err
		}
		data, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return 1, err
		}
		sig, err := os.ReadFile(fs.Arg(0) + ".sig")
		if err != nil {
			return 1, err
		}
		if err := update.VerifySums(pub, data, sig); err != nil {
			return 1, err
		}
		fmt.Fprintf(out, "%s: signature OK\n", fs.Arg(0))
		return 0, nil
	case "haskey":
		if update.Signed() {
			return 0, nil
		}
		return 1, nil
	}
	return 2, errors.New(usage)
}

func keygen(privPath, pubPath string, out io.Writer) (int, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return 1, err
	}
	// O_EXCL: never overwrite a key that may already be in use.
	f, err := os.OpenFile(privPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 1, err
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(privPath)
		return 1, err
	}
	pubText := base64.StdEncoding.EncodeToString(pub)
	if err := os.WriteFile(pubPath, []byte(pubText+"\n"), 0o644); err != nil {
		return 1, err
	}
	fmt.Fprintf(out, "Private key written to %s (keep it secret; it is not shown here).\n", privPath)
	fmt.Fprintf(out, "Public key (put it in internal/update/signkey.go):\n%s\n", pubText)
	return 0, nil
}
