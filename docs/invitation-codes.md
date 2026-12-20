# Design: short invitation codes and inviting a participant again

Status: the server part is built; the app, the Cockpit and the local vault follow.

## Why

1. **The invitation link is long.** It carries a signed token (JWT) of about 285 characters, so the QR code has 65 x 65
   modules and is hard to scan from a screen or a small print.
2. **A participant cannot come back.** An invitation works once. With a new phone, after reinstalling the app, or after
   switching to another account by accident, only `UPDATE account SET activated_at = NULL` in the database helps. That
   also makes every earlier, unexpired link of that account usable again.
3. **Access to an account cannot be revoked.** An account token stays valid until it expires, also on a lost phone.
4. **Access ends after a year.** An account token expires 365 days after activation and is not renewed. From then on
   the participant needs a new invitation, which the server refuses for an activated account.

## Invitation code

- 16 random characters (80 bits) from an alphabet of 32 without I, L, O and U, for example `K7MQ4XRT9WDH2CJP`.
  Guessing one is not feasible. It says nothing about the participant or the campaign.
- The link keeps its form: `https://energiegedrag.nl/nfh/activate?prod_token=K7MQ4XRT9WDH2CJP`. It shrinks from about
  332 to 65 characters and the QR code from 65 to 33 modules per side. The invitation page, the app link and the Google
  Play referrer pass the value on unread, so they need no change.
- The server stores only the SHA-256 hash, so a copy of the database contains no usable invitations. The Cockpit still
  shows a link once.
- New table `account_invitation`: `account_id`, `code_hash` (unique), `created_at`, `expires_at`, `used_at`.

| Situation | Valid for |
|---|---|
| First invitation (may be printed and posted weeks later) | 1 year, as now |
| Inviting an active participant again (gives access to existing measurements) | 14 days |

Using one code marks every open code of that account as used, in one transaction, so two phones cannot both succeed.
Until then earlier codes of a participant who has not activated yet keep working, as now: a sheet already in the post
stays usable.

## Inviting again

In the Cockpit an active participant gets the button **Opnieuw uitnodigen**. The dialog explains what happens and has one
choice, off by default: *Telefoon kwijt of gestolen: oude telefoon nu meteen afsluiten*.

- **Default:** the old phone keeps working until the new invitation is used. Nothing is lost when it never is.
- **Lost or stolen:** the old phone loses access at once.

The account, its measurements, its devices and `activated_at` ("active since") stay as they are. **Devices have their own
tokens and keep uploading;** nothing has to be paired again.

The local vault needs the same button, because it keeps the link for the mail and the shipping sheet. An invitation made
in the Cockpit itself does not reach the vault.

## Server

- `account.tokens_valid_from` (nullable): the middleware refuses (401) account tokens issued before it. Same approach as
  for devices in #53, which changes the same middleware: whichever is merged second needs a small adjustment.
  Null, as for all existing accounts, changes nothing.
- `POST /account/activate` accepts a code or an old JWT as bearer. Old links stay valid until used or expired, and app
  versions that are already installed can activate with a code.
- `GET /account/invitation` (code or JWT as bearer): `account_id` and state `open`, `used` or `expired`. The app needs it
  because, unlike a JWT, a code does not show which account it is for.
- `POST /admin/accounts/{account_id}/invitation` accepts `{"reinvite": true, "revoke_now": false}`. Without `reinvite` an
  activated account still gives 409, so an older Cockpit behaves as before. Inviting again always uses a code, also while
  codes are switched off: a JWT cannot activate an account twice.
- Both database changes are additions and are made at startup.

## App

- Ask `GET /account/invitation` before activating, so "switch to another account?" and "already active on this phone"
  keep working with codes.
- On 401: say that this phone no longer has access (another phone took over, or access expired) and how to get a new
  invitation, instead of a general error.
- Optional: type the code by hand when scanning fails.

## Order

1. Server that understands codes but still issues JWTs (setting `NFH_INVITATION_CODES`, default off).
2. App, after gearup-app #105.
3. Cockpit and vault: the button.
4. Switch codes on, once the installed apps are updated. An older app would not ask before switching accounts.

None of these steps touches device tokens or firmware.

## Tests

- A code works once; two simultaneous activations give one success; expired and unknown codes are refused.
- Old JWT invitations still work once, and do not work again after inviting again.
- The old phone works until the new invitation is used and then gets 401; with `revoke_now` it gets 401 at once.
- A device of that account keeps uploading throughout, and `activated_at` does not change.

## Not included

Automatic renewal of account tokens (see [token lifetimes](../TODO.md#tokens)). Inviting again is the way back in until
then.
