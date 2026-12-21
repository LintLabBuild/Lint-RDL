package update

// SigningPublicKey is the ed25519 public key (standard base64, 32 bytes)
// that release checksum files are signed with. While it is empty, rdl
// cannot check the signature and trusts SHA256SUMS.txt from the release
// page alone, as before. Once it is set, every update must come with a
// SHA256SUMS.txt.sig made by the matching private key, which only the
// release workflow holds (repo secret RDL_SIGNING_KEY). See
// docs/RELEASING.md for how to make the key pair and fill this in.
var SigningPublicKey = "a02VxYFL9mOF9eB4VytEUK+ooFIVpYTNQGUorTFmbKE="
