### Added

- **Crypto tier values 4 (TrustZone) and 5 (SoC enclave)** (#608, owner question 323): `TFW_CRYPTO_TRUSTZONE` and `TFW_CRYPTO_SOC_ENCLAVE` in `include/tfw/types.h` and `tfw.CryptoTrustZone` / `tfw.CryptoSoCEnclave` in the Go SDK; the values are categories, not a ranking; ADR #15 question 5 is closed and the board pages state each board's tier.

### Fixed

- `docs/host-sdk/api.md` describes `tfw.CryptoTier` as a category of root of trust, not a strength, as the Go type does (#608).
