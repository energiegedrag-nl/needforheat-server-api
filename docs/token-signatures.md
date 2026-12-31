# Signatures of tokens, and elliptic curves

On 30 December 2026 US agencies named elliptic curves such as P-256 and Ed25519 among the cryptography to move away from soon, after AI labs found faster ways to derive a private key from public data. No public attack was known on 1 January 2027. P-384, P-521 and RSA were not on the list (press reports; the statement itself could not be read automatically). NIST's post-quantum standards are not affected.

## What it means here

| Where | What | Affected | Action |
|---|---|---|---|
| Tokens of devices, accounts and admins (this server) | ES256 (P-256) | **yes** | HS256 since this version; see below |
| Vault of the Cockpit (age) | X25519 | **yes**: a copy taken now can be read later | hybrid ML-KEM-768 + X25519 keys; TODO `pqc` |
| Backups of the server (age) | hybrid ML-KEM-768 + X25519 since 6 December 2026 | no | none |
| Home key of the devices | derived from the P-256 key | yes, but only within radio range | firmware first; see below |
| HTTPS of api, manuals and the site | hybrid X25519MLKEM768 offered; certificates RSA, chain RSA | no | none; keep RSA (or P-384) |
| SSH to the server | hybrid key exchange (mlkem768x25519); host and user keys Ed25519 | keys: yes, SSH is on the LAN and VPN only | other key types once OpenSSH on both sides has them |
| HTTPS of the devices | classical key exchange (mbedTLS) | yes: recorded traffic (pseudonymous measurements, the device's token) | wait for ML-KEM in a production release of ESP-IDF |
| Bluetooth pairing | Security 1: X25519 with the proof of possession | yes, only for someone nearby at that moment | firmware TODO `security` |

Checked on 1 January 2027.

## Tokens

Someone who has one ES256 token can compute the public key from it. If P-256 breaks, the private key follows, and with it a token for any account, device or admin. Only this server makes and checks tokens, so it needs no public key: new tokens are HS256 (HMAC) with a random key in `data/token.key`, made at the first start. **Back up this file together with `data/key.pem`**: without it all new tokens are invalid.

### Legacy tokens

Devices and phones keep their old token for up to a year, and the firmware cannot fetch a new one. So the server first learns which old tokens are in use, then accepts only those. A forged one has a valid signature, but is not on the list. `NFH_LEGACY_TOKENS`:

1. `learn` (default): accept all old tokens and record the hash of each in the table `legacy_token`. As safe as before, not safer.
2. `known`: accept only the recorded ones. Switch to this **as soon as all devices and phones in use have been seen**, a few weeks at most, and before an attack is public: a token forged while learning is recorded as well. Compare with `SELECT kind, subject_id, created_at FROM legacy_token`. What was not seen is refused: that device must be paired again, that phone invited again, that admin reactivated (`admin reactivate`). Unused invitations that contain a JWT stop working too: send a new one.
3. `off`: accept none. From one year after the update all old account and device tokens have expired.

Going back to an older server version refuses all tokens made since the update.

### Home key

`HomeKey` is still derived from `data/key.pem`. A device that gets another home key takes it for another account and forgets its registered smartphones. So the firmware must first learn to keep them, then the key can come from `data/token.key`.
