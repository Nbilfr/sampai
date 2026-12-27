# Sampai

Sampai takes events from GitHub, or from your own code over HTTP, and delivers them to Discord, Telegram or any server. If the other side is down it keeps trying for three days, and it records every attempt.

Running at https://sampai-nine.vercel.app. "Hubungkan repo" opens a workspace without an account; it is deleted after 24 hours. The interface is in Indonesian.

The backend is Go, the dashboard is Vue 3 with TypeScript, and the queue lives in PostgreSQL. Everything builds into one binary.

## Not every failure is an outage

The first version only delivered signed webhooks to other people's servers. There, any failure means the same thing: wait and try again. Discord and Telegram broke that assumption, because most of their errors say something else.

| Answer | Meaning | What happens |
| --- | --- | --- |
| 429 | Too fast | The channel is held for as long as the service asks. The message keeps its place, and the retry schedule does not move |
| Discord 401, 403 or 404, Telegram "bot was kicked" | Access withdrawn | Sending stops after that one request. Messages wait until someone connects the channel again |
| 400 | This message will never be accepted | Only this message fails. The next one goes out |
| 5xx, timeout | Outage | Up to ten attempts over three days. Five failures in a row pause the endpoint, and a single message then probes it |

Discord counts requests to deleted webhooks against the sender, which is why a 404 is never repeated. Its limits are read from the response headers, as its documentation asks. Telegram has no such headers, so messages to one chat are spaced one second apart, or three seconds in a group.

The hold is a column on the endpoint row that all workers check when they claim work. Two workers therefore cannot exceed a limit together. The mapping is in [`internal/delivery/chat.go`](internal/delivery/chat.go), and the queue in [`internal/store/queue.go`](internal/store/queue.go).

## How a message travels

GitHub signs each request with a shared secret. Sampai checks `X-Hub-Signature-256` over the raw body before parsing anything, then stores the message and its deliveries in one transaction and answers 202. GitHub does not retry on its own, so nothing slow happens before that answer. A redelivery from GitHub carries the original id and is recognised.

Workers claim deliveries with `for no key update skip locked` and hold them on a 45 second lease. When a worker dies, its leases run out and another one continues. `TestKilledWorkerLosesNothing` kills a worker process in the middle of 200 messages and checks that all of them arrive.

Requests to your own servers follow [Standard Webhooks](https://github.com/standard-webhooks/standard-webhooks/blob/main/spec/standard-webhooks.md): HMAC-SHA256 signatures, and a challenge that a new address must answer first. IP addresses are checked when the connection opens, so DNS cannot point an endpoint at the internal network.

Bot tokens and webhook addresses are encrypted with AES-256-GCM. The API never returns them, and errors that would contain them are reduced to a word before they are stored.

## Running it

With Docker:

```
echo "MASTER_KEY=$(openssl rand -base64 32)" > .env
docker compose up --build --scale kirim=2
```

Without Docker you need Go 1.26 and Node.js 24. This downloads PostgreSQL into `.data`:

```
npm --prefix web ci && npm --prefix web run build
go run ./cmd/dev
```

Then open http://localhost:8080. GitHub can only reach an address that is public, so set `PUBLIC_URL` when you use a tunnel.

To connect a repository, open Sumber and copy the address and secret into the repository's webhook settings. Then open Tujuan and paste a Discord webhook address, or a bot token from @BotFather. Sampai posts one message there before it saves the endpoint.

| Variable | Default | |
| --- | --- | --- |
| `DATABASE_URL` | required | A direct connection, because `LISTEN` does not work through PgBouncer. `DATABASE_URL_UNPOOLED` wins if both are set |
| `MASTER_KEY` | required | 32 random bytes in base64, printed by `sampai key`. At least 16 bytes in hex also work |
| `PUBLIC_URL` | `http://localhost:8080` | The address others use |
| `TRUSTED_PROXIES` | 0 | Proxies in front of the service |
| `SLOTS`, `MAX_CONNS` | 64, 12 | Parallel deliveries and database connections per process |
| `GUESTS`, `SIGN_UP` | true | Guest workspaces and registration |
| `FRONT_APP` | none | Id of an app whose GitHub deliveries the front page shows. Private repositories are left out |
| `KEEP_DAYS` | 14 | Days before messages are deleted |
| `ALLOW_PRIVATE_TARGETS` | false | Allow endpoints on the internal network |

`sampai serve` runs only the API and `sampai worker` only the sender.

## Tests

`go test ./...` runs the service against a real PostgreSQL. Discord and Telegram are replaced by a local server that gives the answers their documentation describes: rate limits, deleted webhooks, a bot that was removed. GitHub's signature check is tested with the example from GitHub's own documentation. `npm --prefix web test` covers the schedule shown in the dashboard. CI also starts the Docker setup with two workers and sends a message through it.

`UKUR=1 go test -run Throughput -v ./test` measures speed below the HTTP layer. On one 16-thread laptop, with PostgreSQL on the same machine, it stored about 4,000 messages and delivered about 3,000 per second to a local endpoint.

## Known limits

- A message can arrive twice, for example when a worker dies after sending and before recording it. Servers can recognise it by `webhook-id`; chats cannot.
- Order is not guaranteed once a message has to be retried.
- The hosted copy runs in a container that sleeps after five idle minutes. An event from GitHub wakes it, but a retry that falls due while it sleeps waits for the next visit or event.
- Pushes too large to store are shortened to their first commits, with the total kept.
- There is no email. Addresses are not verified, and a forgotten password cannot be reset.
- `MASTER_KEY` cannot be changed without entering every token again.

## Monitoring

The hosted copy sends request traces to [Telusur](https://telusur-ivory.vercel.app), where anyone can see them. They contain the method, route pattern, status, duration and query names such as `SELECT messages`, but no IP addresses, message contents or ids. A copy you run yourself sends nothing unless `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` is set.

## Sources

- GitHub: [validating webhook deliveries](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries), [events and payloads](https://docs.github.com/en/webhooks/webhook-events-and-payloads)
- Discord: [webhooks](https://discord.com/developers/docs/resources/webhook), [rate limits](https://discord.com/developers/docs/topics/rate-limits)
- Telegram: [Bot API](https://core.telegram.org/bots/api), [limits](https://core.telegram.org/bots/faq#my-bot-is-hitting-limits-how-do-i-avoid-this)
- PostgreSQL: [the locking clause](https://www.postgresql.org/docs/17/sql-select.html#SQL-FOR-UPDATE-SHARE)
- AWS: [exponential backoff and jitter](https://aws.amazon.com/blogs/architecture/exponential-backoff-and-jitter/)
