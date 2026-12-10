package install

import "testing"

func TestPathAdd(t *testing.T) {
	dir := `C:\Users\a\AppData\Local\Programs\rdl`
	got, ch := PathAdd(`C:\Windows;C:\Go\bin`, dir)
	if !ch || got != `C:\Windows;C:\Go\bin;`+dir {
		t.Fatalf("add: %q %v", got, ch)
	}
	if got, ch = PathAdd(got, dir+`\`); ch {
		t.Fatalf("already there (trailing slash): %q", got)
	}
	if got, ch = PathAdd(`c:\users\A\appdata\local\programs\RDL`, dir); ch {
		t.Fatalf("case-insensitive: %q", got)
	}
	if got, ch = PathAdd("", dir); !ch || got != dir {
		t.Fatalf("empty: %q", got)
	}
	if got, _ = PathAdd(`C:\x;`, dir); got != `C:\x;`+dir {
		t.Fatalf("trailing ;: %q", got)
	}
}

func TestPathRemove(t *testing.T) {
	dir := `C:\r\rdl`
	got, ch := PathRemove(`C:\a;C:\r\rdl\;C:\b`, dir)
	if !ch || got != `C:\a;C:\b` {
		t.Fatalf("%q %v", got, ch)
	}
	if got, ch = PathRemove(got, dir); ch || got != `C:\a;C:\b` {
		t.Fatalf("%q %v", got, ch)
	}
}
