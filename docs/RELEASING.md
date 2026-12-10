# Releasing

Work happens on branches, releases happen automatically.

```
feature branch  ->  PR into dev  ->  (test on dev)  ->  PR dev into main  ->  auto release
```

1. Make a branch for each feature/fix and open a PR into `dev` (not `main`).
2. When `dev` has what you want to ship, open one PR `dev` -> `main` and merge it.
3. The `auto-release` workflow gives main the next version tag (patch +1:
   v0.1.3 -> v0.1.4) and the `release` workflow builds the Windows exe/setup,
   Linux/macOS tarballs, browser extensions and SHA256SUMS, and publishes the release.

Version control from the merge commit message:

- `[minor]` -> v0.2.0, `[major]` -> v1.0.0
- `[skip release]` -> merge without making a release (docs only, etc.)

Repo settings (one-time, in GitHub): create the `dev` branch from main; set
`dev` as the default branch (so PRs target it); protect `main` (require a PR and
the `ci` checks, no direct pushes); Settings -> Actions -> General -> workflow
permissions: "Read and write".

Manual tag push (`git tag vX.Y.Z && git push origin vX.Y.Z`) still works.
