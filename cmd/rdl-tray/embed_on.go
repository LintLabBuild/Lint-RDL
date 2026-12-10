//go:build windows && embedrdl

package main

import _ "embed"

// The release build puts the matching rdl.exe here (see release.yml), so one
// downloaded file can install everything.
//
//go:embed embedded/rdl.exe
var embeddedRDL []byte
