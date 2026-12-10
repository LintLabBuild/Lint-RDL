# Releasing

Releases are manual, so only versions you choose get made.

    git tag v0.1.4 && git push origin v0.1.4

Pushing a `v*` tag runs the `release` workflow: it tests, builds the Windows exe
and setup, Linux/macOS tarballs, browser extensions and SHA256SUMS, and
publishes the release. To rebuild the files of an existing tag, run the
workflow by hand (Actions -> release -> Run workflow) with that tag.
