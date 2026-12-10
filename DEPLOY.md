# Deploying Apex

The whole stack runs on one server with Docker Compose. Caddy gets the HTTPS
certificate by itself, and it is the only service reachable from the internet.

## What you need

- A server with at least 4 vCPUs and 8 GB of RAM, running Ubuntu 24.04. The
  integrations worker alone uses about 3 GB once all 707 packages are loaded.
- A domain you can edit DNS for
- A Gemini API key from https://aistudio.google.com/apikey

## Steps

**1. Point the domain at the server.** Create an `A` record for your domain with
the server's IP address. If you use Cloudflare, set it to "DNS only" (grey cloud).
Behind its proxy, every visitor would look like the same few IPs and share one
rate limit.

**2. Install Docker and open the ports.** Run on the server:

```bash
curl -fsSL https://get.docker.com | sh
```

```bash
ufw allow 22,80,443/tcp && ufw --force enable
```

**3. Get the code.**

```bash
git clone -b launch/public-site https://github.com/satyanvm/Apex.git && cd Apex
```

**4. Generate the config.** Replace the domain with yours. This creates `.env`
with random secrets.

```bash
./scripts/init-prod-env.sh yourdomain.com
```

**5. Add your Gemini key.** Open `.env` and fill in `GEMINI_API_KEY`.

```bash
nano .env
```

**6. Start it.** The first build takes several minutes.

```bash
docker compose -f docker-compose.prod.yml up -d --build
```

**7. Check it.** Open `https://yourdomain.com/playground` and compile a workflow.

```bash
docker compose -f docker-compose.prod.yml ps
```

`migrate` should show as exited (0), and everything else as running. The first
visit can take a few seconds while Caddy gets the certificate.

## What's public

| Path | Access |
|---|---|
| `/`, `/playground`, `/signin`, `/signup`, `/api/public/*`, `/api/auth/*`, `/api/health` | Anyone |
| `/api/hooks/*` | Anyone, because third-party webhooks call it |
| Everything else, including the console at `/dashboard` | A signed-in account |

The public playground only compiles. It never saves a workflow or starts a run;
its "Run this workflow" button sends visitors through sign-up first.

Anyone can create an account with an email and password. Each account sees and
uses only the credentials it saved, and can change and run only the workflows
it created. Workflows and runs are listed for every account. Workflows created
before accounts existed belong to no account: anyone signed in can run them
with their own credentials, and nobody can edit them.

There is no password reset or email verification yet. Signing in with Google
proves the address: if a password account already used that email, its
password stops working and it signs in with Google from then on, so nobody who
registered someone else's address keeps access.

## Controlling cost

These limits are in `.env`. Restart the API after changing them with
`docker compose -f docker-compose.prod.yml up -d api`.

| Setting | Default | Meaning |
|---|---|---|
| `PUBLIC_COMPILE_PER_HOUR` | 6 | Fresh compiles per visitor per hour |
| `PUBLIC_COMPILE_DAILY_BUDGET` | 200 | Fresh compiles per UTC day, for everyone combined |
| `PUBLIC_COMPILE_MAX_CONCURRENT` | 3 | Compiles running at once |
| `PUBLIC_COMPILE_MAX_PROMPT` | 1200 | Longest prompt, in characters |
| `PUBLIC_COMPILE_MAX_NODES` | 40 | Largest graph the demo will write |
| `PUBLIC_COMPILE_TIMEOUT_S` | 240 | Longest one compile may run |
| `RUN_LIMIT_PER_DAY` | 20 | Runs each account can start per rolling 24 hours (0 = no limit) |
| `COMPILE_LIMIT_PER_DAY` | 20 | Compiles each account can do in the console per rolling 24 hours (0 = no limit) |

Repeated prompts are served from memory and cost nothing. Counters are held in
memory, so restarting the API resets them.

Set a spending cap on your Gemini key too. The limits above bound how many
compiles run, not what your provider charges for each one.

## Optional services

The stack boots without these. A run that reaches a node needing one fails that
node and names what's missing.

| Service | Variables | Needed for |
|---|---|---|
| Browserbase | `BROWSERBASE_API_KEY`, `BROWSERBASE_PROJECT_ID` | Browser nodes |
| SMTP | `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_FROM` | Email nodes |
| Langfuse | `LANGFUSE_HOST`, `LANGFUSE_PUBLIC_KEY`, `LANGFUSE_SECRET_KEY` | Tracing LLM calls |
| Google OAuth client | `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | "Continue with Google", and one-click Gmail, Sheets, Drive and Calendar |
| Other OAuth apps | `OAUTH_<PROVIDER>_CLIENT_ID`, `OAUTH_<PROVIDER>_CLIENT_SECRET` | One-click Slack, GitHub, Notion, Microsoft, … (see `.env.example`) |
| Telegram bot | `TELEGRAM_BOT_TOKEN` | Connecting Telegram by tapping Start, with no token or chat id to copy |

### Google sign-in and one-click connections

Create one OAuth client at https://console.cloud.google.com/apis/credentials
(type: Web application) with these two authorized redirect URIs:

```
https://yourdomain.com/api/auth/google/callback
https://yourdomain.com/api/oauth/callback
```

Put its id and secret in `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`. While the
Google app is in Testing mode, only the test users you list on its consent screen
can connect Gmail, Sheets or Drive. Publishing it with those scopes needs
Google's verification. Sign-in alone (openid, email, profile) needs none.

Every other provider's app uses `https://yourdomain.com/api/oauth/callback`.
Integrations whose provider has no app configured keep the paste-a-token form.

For Telegram, create a bot with @BotFather and set `TELEGRAM_BOT_TOKEN`. Users
then connect by opening the bot and tapping Start. The bot can only message the
chat each user connected.

Step-by-step instructions for Google, Telegram, Slack, GitHub, Microsoft and
every other provider are in [docs/oauth-setup.md](docs/oauth-setup.md).

## Updating

```bash
git pull && docker compose -f docker-compose.prod.yml up -d --build
```

New database migrations are applied automatically on start.

## Backups

Keep a copy of `.env`. Without `AGENTLY_CREDENTIALS_KEY`, stored credentials
can't be decrypted. To back up the database:

```bash
docker compose -f docker-compose.prod.yml exec -T postgres pg_dump -U agently agently > apex-backup.sql
```

### Site visitors

Sign in as the site owner and open `/api/auth/me` in the same browser. Set
`VISITOR_ADMIN_MEMBER_ID` in the API environment to that account's `user.id`.
Apply migration `0017_visitors.sql` and recreate the API and web services with
the new build. The account menu then links to **Site visitors** at `/visitors`.

Recording starts when the new web app is served. Each page navigation updates
the first and latest visit, page-view count and latest site section. Signed-in
activity is grouped by account. Anonymous activity is grouped by a first-party
browser cookie and stays separate after sign-in.
