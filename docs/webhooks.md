# Webhooks

cmsy sends a `POST` request to your address after content changes. The requests
use the format of [Standard Webhooks](https://www.standardwebhooks.com). A
tenant admin adds webhooks on the page **Webhooks** in the menu. A tenant can
have 20.

**Answer fast, and expect a delivery twice.** Answer `2xx` before you do slow
work. Use the header `webhook-id` to find a delivery that you got before.

## Body

```json
{
  "type": "content.changed",
  "timestamp": "2026-12-24T10:00:00.000Z",
  "data": {
    "tenant": "bakery",
    "events": [
      {
        "type": "entry.published",
        "at": "2026-12-24T10:00:00.000Z",
        "entry": { "id": "0b8f7c1e-9a57-4f0e-9a3e-1f6f1a2b3c4d", "type": "product" },
        "locales": ["en"]
      }
    ],
    "truncated": false
  }
}
```

| `type` of an event  | When                                                                                        | More fields        |
| ------------------- | ------------------------------------------------------------------------------------------- | ------------------ |
| `entry.published`   | An entry, or one of its languages, is published.                                            | `entry`, `locales` |
| `entry.unpublished` | An entry, or one of its languages, is unpublished.                                          | `entry`, `locales` |
| `entry.deleted`     | A published entry is deleted.                                                               | `entry`, `locales` |
| `asset.changed`     | An asset that a published entry uses has a new file, name, alternative text or focus point. | `asset.id`         |
| `schema.changed`    | A content type, a block type or a language changes.                                         | none               |

- The body has no content and no names of users. Read the content from the
  content API.
- `locales` is empty for a content type without languages.
- In `entry.published`, `locales` has the languages that changed. If the type
  has shared fields, a publishing can change all languages, so `locales` has all
  published languages of the entry.
- The button "Send test" sends a body with `"type": "webhook.test"` and no
  events.

### Collected events

A webhook can collect events for up to 600 seconds. Then one request has all of
them. The time starts at the first event. The request can be some seconds late.
Without collection, each event is one request.

- For one entry or asset, the body has only the last event. An earlier event can
  have other `locales`, so read the whole entry again.
- A body has at most 100 events. If there are more, `truncated` is `true`. Then
  read all content again.

## Headers

| Header              | Value                                                    |
| ------------------- | -------------------------------------------------------- |
| `content-type`      | `application/json`                                       |
| `user-agent`        | `cmsy-webhooks`                                          |
| `webhook-id`        | The ID of the delivery. It is the same for each attempt. |
| `webhook-timestamp` | The time of this attempt, in seconds since 1970.         |
| `webhook-signature` | `v1,` and a signature in base64.                         |

## Check the signature

The signature is HMAC-SHA256 of `webhook-id.webhook-timestamp.body`. The key is
the secret without the prefix `whsec_`, decoded from base64. cmsy shows the
secret one time.

After you make a new secret, each request has two signatures for 24 hours: one of
the new secret and one of the old secret. A space separates them. Accept the
request if one of them is correct. cmsy keeps only one old secret: if you make a
second new secret in these 24 hours, the first secret ends immediately.

This example uses Node.js without a library.

```js
import { createHmac, timingSafeEqual } from "node:crypto";
import { createServer } from "node:http";

// body must be the bytes of the request as they came, before JSON.parse.
function verify(secret, headers, body) {
  const id = headers["webhook-id"];
  const timestamp = headers["webhook-timestamp"];
  const signatures = headers["webhook-signature"];
  if (!id || !timestamp || !signatures) return false;
  // Refuse old requests, so that nobody can send one again later.
  if (!(Math.abs(Date.now() / 1000 - Number(timestamp)) <= 300)) return false;

  const key = Buffer.from(secret.replace(/^whsec_/, ""), "base64");
  const expected = createHmac("sha256", key).update(`${id}.${timestamp}.`).update(body).digest();
  return signatures.split(" ").some((signature) => {
    const [version, value] = signature.split(",");
    if (version !== "v1" || !value) return false;
    const got = Buffer.from(value, "base64");
    return got.length === expected.length && timingSafeEqual(got, expected);
  });
}

createServer(async (req, res) => {
  const chunks = [];
  for await (const chunk of req) chunks.push(chunk);
  const body = Buffer.concat(chunks);
  if (!verify(process.env.CMSY_WEBHOOK_SECRET, req.headers, body)) {
    res.writeHead(401).end();
    return;
  }
  res.writeHead(204).end();
  // Do the slow work here, after the answer.
}).listen(3000);
```

## Answers and repeats

- A status from 200 to 299 is a success.
- cmsy waits 15 seconds for the answer. It does not follow redirects.
- `410 Gone` turns the webhook off.
- After a different answer, or no answer, cmsy tries again after 5 seconds,
  5 minutes, 30 minutes, 2 hours, 5 hours, 10 hours, 14 hours and 20 hours. Each
  wait can be up to 10 % longer. Then the delivery has failed.
- With `429` or `503`, the header `Retry-After` can make a wait longer, up to
  24 hours.
- A test is not repeated.

A repeat has the same `webhook-id` and body. It has a new timestamp and
signature.

Deliveries can arrive in a different order from the changes. Do not use the body
as the state of the content. Read the current content.

cmsy keeps the deliveries of the last 30 days. You can send a delivery again,
with the same `webhook-id` and body. While a webhook is off, cmsy does not keep
new events.

## Addresses

The address must be `http` or `https`, without a user name or a password. cmsy
sends requests only to public IP addresses. It checks the address again before
each request.

To allow receivers in a private network or on the same computer, set
`CMSY_WEBHOOK_ALLOW_PRIVATE=true`. Then each tenant admin can send requests to
the network of the server. Set it only if you trust all of them.

The server sends at most 3 requests at the same time for one tenant and 20 for
all tenants. These limits are for each server process. Tenants take turns, so a
slow receiver of one tenant does not delay the others.
