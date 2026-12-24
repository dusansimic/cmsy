# Login providers

Each tenant can have one OpenID Connect (OIDC) provider. Then its users can sign
in with it. Login with a password stays on. The deployment administrator sets it
up.

**Tested:** Keycloak and authentik run in an automatic test each night. **Google
is not tested with the real Google service.**

## In cmsy

1. Open **Tenants**, select the tenant and then **Login provider**.
2. Select the **Preset**: **authentik**, **Keycloak**, **Google** or **Other
   OpenID Connect**.
3. Copy the **Callback address**. You need it in the provider. It has this form:

   ```
   https://cms.example.com/auth/callback/<key of the tenant>
   ```

4. Enter the values of your provider (see below), the **Client ID** and the
   **Client secret**.
5. Enter a **Button label**. The sign-in page shows "Continue with" and this
   text.
6. Turn on **Show the provider button on the sign-in page** and select
   **Save provider**.
7. Select **Test sign-in**. It does a real sign-in and creates no user. If it
   fails, the page tells the reason.

cmsy asks for the scopes `openid email profile`. The server of cmsy must reach
the provider. An `http` address works only for a host in a private network.

## Keycloak

In Keycloak, make a client in your realm:

| Setting               | Value                        |
| --------------------- | ---------------------------- |
| Client type           | OpenID Connect               |
| Client authentication | On (a confidential client)   |
| Authentication flow   | Standard flow                |
| Valid redirect URIs   | the callback address of cmsy |

Copy the client secret from the tab **Credentials**.

In cmsy: **Address of the provider** is the address of Keycloak, for example
`https://id.example.com`. **Realm** is the name of the realm.

## authentik

In authentik:

1. Make a provider of the type **OAuth2/OpenID**:
   - Client type: **Confidential**.
   - Redirect URI: the callback address of cmsy.
   - **Signing key:** select one. Without it, authentik signs with HS256, and
     cmsy refuses it.
   - Scopes: `openid`, `email` and `profile`.
2. Make an application with this provider. Note its slug.

In cmsy: **Address of the provider** is the address of authentik, for example
`https://auth.example.com`. **Application slug** is the slug of the application.

Since version 2025.10, authentik sends "email not verified". If you use
**Allowed email domains**, turn on **Trust emails from this provider**, or
change the email mapping in authentik.

## Google

In the Google Cloud console, make an OAuth client ID of the type **Web
application**. Add the callback address of cmsy as an **Authorized redirect
URI**. Copy the client ID and the client secret.

In cmsy, select the preset **Google**. There is no address to enter.

**This preset is not tested with the real Google service.** Use
**Test sign-in** before you tell your users.

## Other providers

Select **Other OpenID Connect** and enter the **Issuer address** exactly as the
discovery document of the provider shows it
(`<issuer>/.well-known/openid-configuration`), with or without the last slash.
The provider must sign the ID token with an asymmetric algorithm, for example
RS256. We did not test other providers.

## Who can sign in

A person who signs in the first time does not get access. cmsy makes a request:

- The person sees "Waiting for approval". There is no session.
- The administrator of the tenant approves the request on the page **Users**.
  The deployment administrator can also do it on **Waiting users**.
- The new user has the role **Writer**. The administrator can change it.

**Allowed email domains** limits who can ask: one domain on each line, at most 50. A domain must be exactly the same; a subdomain is another domain. An empty
list lets everyone ask. With Google, cmsy compares the Google Workspace domain
of the account. A personal account counts only if its address ends with
`@gmail.com`.

**Approve only people that you know.** The list of domains is not a list of
people.

**Trust emails from this provider** accepts an email address that the provider
did not verify. Turn it on only if users cannot enter any address they want at
the provider.

## Users that exist already

cmsy does not connect accounts by the email address. A user who has a password
first signs in with it, opens **My profile** and connects the provider there. An
invite link is another way for a new person: it needs no approval.

## When you change the provider

If the change gives another issuer (another address, realm, application or
preset), or if you delete the provider, cmsy disconnects all accounts of the old
provider. A user without a password then needs a password reset link.

If `CMSY_PUBLIC_URL` changes, set the new callback address in the provider.
