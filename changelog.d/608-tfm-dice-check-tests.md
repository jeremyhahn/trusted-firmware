### Changed

- **TF-M DICE check tests (#608).** tfm-dice-check's argument, file and check refusals and tfmdice's alias-key, digest, signature-algorithm and missing-evidence refusals are tested, and both packages meet the 90% coverage floor.
- **TF-M DICE check verifies with go-xkms (#608).** tfmdice.Check routes the alias certificate through go-xkms dice.Verify (nonce, UEID, device-signed leaf, operational flags; notSecure alone tolerated for the software root), requires the application measurement (claim 273) through sdk/go, and refuses an alias certificate outside its validity window; the DeviceID key the partition reports stays the pinned anchor.
