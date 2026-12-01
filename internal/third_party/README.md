# Third-party code

Small, unmodified-in-substance copies of BSD-licensed Go packages, kept here so the
build has no dependency on golang.org/x modules. See LICENSE.golang-x.

| Package | Source | Changes |
| --- | --- | --- |
| `argon2` | golang.org/x/crypto/argon2 v0.59.0 | Import path of blake2b; generic (non-assembly) implementation only |
| `blake2b` | golang.org/x/crypto/blake2b v0.59.0 | Generic implementation only; no crypto.Hash registration |
| `bmp` | golang.org/x/image/bmp v0.48.0 (reader only) | Inlined `safemath.Mul3` |
