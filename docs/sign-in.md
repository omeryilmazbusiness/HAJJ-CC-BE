# Forgotten passwords and company sign-in

## Forgotten password

`PASSWORD_RESET_DELIVERY=email` lets people replace a forgotten password themselves. The web app asks for the e-mail address or
phone number, `POST /auth/password/forgot` always answers 202, and the owner of the account gets a link to
`APP_BASE_URL/reset-password#token=…` in the language they were reading. The mail leaves from the `GMAIL_*` account.

- A link works once, for 30 minutes. A newer one replaces it. At most 5 an hour per account; more are ignored without a word.
- The answer is the same, and equally fast, whether there is an account or not. A mail that could not be sent is only in the log.
- The new password signs every device out, and a second mail tells the owner about the change.
- Somebody without an e-mail address gets a new password from their manager, as before. SMS needs a sender registered in Saudi
  Arabia; it would be another `PasswordResetSender`.

## Company sign-in

Every company connects its own identity provider in the web app, under Settings > Company sign-in. Supported is OpenID Connect with
Microsoft Entra ID, Google Workspace, or any provider that sends `email_verified` (Okta, Keycloak, Auth0, …). SAML is not.

The server needs `SECRETS_KEY` and `APP_BASE_URL`. The client secret is stored encrypted, bound to its company, and never returned.

What the IT department of the company does:

| | Microsoft Entra ID | Google Workspace |
|---|---|---|
| Where | entra.microsoft.com > App registrations > New | console.cloud.google.com > APIs & Services > Credentials > OAuth client ID |
| Kind | Accounts in this directory only; platform Web | Web application; audience Internal |
| Redirect address | as shown in the settings | as shown in the settings |
| To enter here | Directory (tenant) ID, Application (client) ID, a client secret | Client ID, client secret |

A client secret of Microsoft runs out, after two years at most. Then company sign-in fails until a new one is entered; passwords
keep working.

Rules:

- **Nobody gets an account this way.** The first sign-in finds the user by the e-mail address at the provider and links the two; from
  then on only the unchanging subject of the provider counts. A new e-mail address or a password reset by the manager ends the link.
- The address must belong to one of the company's domains. Google must confirm the Workspace domain (`hd`), other providers must send
  `email_verified`. For Microsoft the directory itself is named, never `common`.
- Administrators always use their password: they stay out of reach of whoever controls the provider or these settings, and can get in
  when the provider is down.
- A first password that somebody else chose stops working with the first company sign-in.
- Closing an account at the provider stops new sign-ins, not a session that is open. Close it here too.
- The address of a provider is entered by a customer, so only public addresses are called, over TLS.
