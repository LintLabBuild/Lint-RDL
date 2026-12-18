package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lintlabbuild/lint-rdl/internal/update"
)

func TestKeygenSignVerify(t *testing.T) {
	dir := t.TempDir()
	priv, pub := filepath.Join(dir, "k"), filepath.Join(dir, "k.pub")
	var out bytes.Buffer
	if code, err := run([]string{"keygen", "-private", priv, "-public", pub}, &out, nil); code != 0 {
		t.Fatal(code, err)
	}
	privText, _ := os.ReadFile(priv)
	pubText, _ := os.ReadFile(pub)
	if strings.Contains(out.String(), strings.TrimSpace(string(privText))) {
		t.Fatal("private key printed")
	}
	if !strings.Contains(out.String(), strings.TrimSpace(string(pubText))) {
		t.Fatal("public key not printed")
	}
	if st, _ := os.Stat(priv); st.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("private key mode %v", st.Mode())
	}
	if code, _ := run([]string{"keygen", "-private", priv, "-public", pub}, &out, nil); code == 0 {
		t.Fatal("overwrote an existing key")
	}

	sums := filepath.Join(dir, "SHA256SUMS.txt")
	os.WriteFile(sums, []byte("abc  rdl.exe\n"), 0o644)
	env := func(k string) string {
		if k == "RDL_SIGNING_KEY" {
			return string(privText)
		}
		return ""
	}
	if code, err := run([]string{"sign", sums}, &out, env); code != 0 {
		t.Fatal(code, err)
	}
	if code, err := run([]string{"verify", "-public", string(pubText), sums}, &out, nil); code != 0 {
		t.Fatal(code, err)
	}
	os.WriteFile(sums, []byte("abd  rdl.exe\n"), 0o644)
	if code, _ := run([]string{"verify", "-public", string(pubText), sums}, &out, nil); code == 0 {
		t.Fatal("changed file verified")
	}
	if code, _ := run([]string{"sign", sums}, &out, func(string) string { return "" }); code == 0 {
		t.Fatal("signed without a key")
	}
	want := 1
	if update.Signed() {
		want = 0
	}
	if code, _ := run([]string{"haskey"}, &out, nil); code != want {
		t.Fatalf("haskey=%d want %d", code, want)
	}
}
