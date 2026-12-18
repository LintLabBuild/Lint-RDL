# Releasing

Releases are manual, so only versions you choose get made.

    git tag v0.1.4 && git push origin v0.1.4

Pushing a `v*` tag runs the `release` workflow: it tests, builds the Windows exe
and setup, Linux/macOS tarballs, browser extensions and SHA256SUMS, and
publishes the release. To rebuild the files of an existing tag, run the
workflow by hand (Actions -> release -> Run workflow) with that tag.

## Signed checksums

`rdl update` trusts a download only when its SHA-256 matches the release's
`SHA256SUMS.txt`. Anyone who can edit a release could swap both, so the
release workflow signs `SHA256SUMS.txt` (file `SHA256SUMS.txt.sig`,
ed25519, Go standard library only) and rdl checks that signature with a
public key built into it (`internal/update/signkey.go`).

The private key never leaves your PC and the repo secret. Set it up once:

1. Make the key pair on your own PC, in the repo folder:

       go run ./cmd/rdl-sign keygen -private rdl-signing.key -public rdl-signing.pub

   The private key goes only into `rdl-signing.key` (it is never printed).
   The public key is printed and saved in `rdl-signing.pub`.
   Do not commit `rdl-signing.key`.

2. Add the private key as the repo secret `RDL_SIGNING_KEY`:

       gh secret set RDL_SIGNING_KEY --repo LintLabBuild/Lint-RDL < rdl-signing.key

3. Put the public key (one line of base64, 44 characters ending in `=`) in
   `internal/update/signkey.go`:

       var SigningPublicKey = "PASTE-THE-PUBLIC-KEY-HERE"

   then commit and push that change.

4. Keep `rdl-signing.key` offline (a USB stick or a password manager), or
   delete it. Losing it means rdl versions with this public key can no
   longer update themselves: you would ship a new key and users would
   update by hand once.

What each release does:

| Secret set | Public key in rdl | Release |
| --- | --- | --- |
| no | no | published unsigned, with a warning (as before) |
| yes | no | signed, with a warning; rdl does not check it yet |
| yes | yes | signed and checked against the built-in key; a mismatch stops the release |
| no | yes | **stops**: rdl would refuse an unsigned release |

An rdl with the public key built in refuses an update whose
`SHA256SUMS.txt.sig` is missing or wrong. Older rdl versions ignore the
signature. To check a release by hand:

    go run ./cmd/rdl-sign verify SHA256SUMS.txt

(with `SHA256SUMS.txt.sig` next to it; `-public KEY` checks another key).
