# Discord Requests for HolyArrs

A [HolyArrs](https://holyarrs.com) plugin: a Discord bot that lets people on
your server search HolyArrs for **movies, shows and music**, request them,
and get a mention when a request is **available**.

| Command (English / Italian) | What it does |
|---|---|
| `/movie` / `/film` | Search a movie, pick it, press **Request** |
| `/show` / `/serie` | Search a show and request the whole show |
| `/music` / `/musica` | Search an artist, then request everything or one album |
| `/requests` / `/richieste` | Your latest requests and where they stand |
| `/link` / `/collega` | Server managers only: link the bot to HolyArrs |

Answers are private to the person who used the command. The alert when a
request is available is posted in the channel, mentioning who asked.

## How requests are made

HolyArrs only takes requests from a plugin **for a person who linked it**.
The bot makes every request for **one** HolyArrs account: the one that
enters the link code. That account's weekly limits and auto-approve apply,
and its requests show in HolyArrs as made through the plugin. Approving and
turning down stay in HolyArrs. A dedicated account, such as `discord`, keeps
these requests apart from your own.

## Needs

- HolyArrs 1.3.2 or newer.
- A Discord application with a bot.

## Set up

1. In the [Discord Developer Portal](https://discord.com/developers/applications),
   create an application, open **Bot**, and press **Reset Token** to copy the
   token. No privileged intents are needed.
2. Under **OAuth2 → URL Generator**, tick `bot` and `applications.commands`,
   then the bot permissions **Send Messages** and **View Channels**. Open
   the URL and add the bot to your server.
3. Install the plugin in HolyArrs and approve what it asks for.
4. In the plugin's settings, paste the token and pick the language. Optionally
   set a requests channel and a role (right-click in Discord, **Copy ID**,
   with Developer Mode on under User Settings → Advanced).
5. In Discord, a server manager runs `/link`. The bot answers with a code;
   the same code is in the plugin's log.
6. In HolyArrs, signed in as the account requests are made for, open
   **My account → Linked plugins** and enter the code.

The commands appear in Discord within a few minutes of the bot's first start.

**Using an application another bot used before** (such as Requestrr): at each
start the plugin removes the commands that application had registered for
single servers, since nothing answers them any more, and says so in its log.
Its own commands are registered for every server and are not touched. If you
still run the other bot, give the plugin its own Discord application instead:
two programs must never share one bot token.

## What it asks for

| | |
|---|---|
| Permissions | `library.read` (search shows and music, and see if a title is in the library: HolyArrs puts those searches under this one), `requests.change` (make requests), `requests.read` (hear about requests), `requests.users.read` (link the account), `alerts.events.subscribe` (know when a request is available) |
| Hosts | `discord.com` and `*.discord.gg` (Discord's API and gateway) |
| Folders | None |
| Data folder | `requests.json`: who asked for what on Discord, kept 180 days |

## What it does not do

- It does not approve, turn down or remove requests, or change the library.
- It asks for a whole show, not single seasons.
- An alert for an artist goes to everyone who asked for that artist through
  the bot, whichever album came in.
- If the plugin is stopped when a request becomes available, no alert is sent
  for it.
- No telemetry and no other hosts.

## Build and test

```sh
go vet ./...
go test ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -mod=readonly -o build/amd64/plugin .
```

## Licence

MIT
