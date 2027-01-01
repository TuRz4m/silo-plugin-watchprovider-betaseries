# BetaSeries for Silo

[Français](README.fr.md) · **English**

A [Silo](https://github.com/Silo-Server/silo-server) plugin that marks the movies and episodes you watch as watched on [BetaSeries](https://www.betaseries.com). It uses the webhook BetaSeries offers for Plex; you don't need a Plex server.

It sends:

- movies and episodes you finish in Silo
- movies and episodes you mark as watched by hand

Only watches made after you connect are sent. Nothing is imported from BetaSeries, and unmarking an item in Silo does not unmark it there.

## Install

You need admin access to Silo, on Linux (x86-64 or ARM64), in Docker or not.

1. Go to **Admin → Integrations → Plugins**, open the **Catalog** tab, and under **Repositories** add:

   ```
   https://github.com/TuRz4m/silo-plugin-watchprovider-betaseries/releases/latest/download/catalog.json
   ```

2. Install **BetaSeries** from the same tab. Silo shows it as unsigned, which is normal for a third-party plugin.

Repeat on each Silo server. New versions arrive through the same catalog.

## Connect a profile

1. Open [the Plex page of your BetaSeries account](https://www.betaseries.com/compte/plex). It shows the webhook URL and the Plex username.
2. In Silo, open **Watch Providers** in your profile settings and connect **BetaSeries**:
   - **Plex username**: exactly the one on the BetaSeries page. Leave it empty if it is empty there.
   - **API key**: paste the whole webhook URL (`https://www.betaseries.com/plex/webhook?token=…`). Silo names this box, and a plugin cannot rename it.
3. Finish an episode, then check that BetaSeries marks it as watched.

Don't skip the last step. BetaSeries gives the same answer whether it accepts a watch or ignores it, so Silo shows "sent" even with a wrong URL or username.

The webhook URL gives access to your account, so treat it like a password. Silo stores it encrypted, and the plugin never logs it.

## If a watch is missing

- **Nothing arrives:** compare the webhook URL and the Plex username with [the BetaSeries page](https://www.betaseries.com/compte/plex), then disconnect and connect again.
- **One episode is missing:** BetaSeries finds episodes by TVDB ID. Check that the episode has one in Silo.
- **One movie is missing:** the same applies to its IMDb ID.
- **Older watches are missing:** watches from before you connected are not sent.

## Develop

```sh
go test ./...
go build -o plugin .
```

To release, set `version` in `manifest.json`, commit, and push the matching tag, for example `v0.1.1`. GitHub Actions builds the binaries and publishes the catalog.

Licensed under [MIT](LICENSE). Not affiliated with BetaSeries, Plex, or Silo.
