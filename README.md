<img src="branding/FerrumNix_Banner.png" />

# FerrumNix

Somewhere on a NAS in the hallway there is a folder called "Scans", another one called "Scans new", a wiki nobody updates, a bookmark export from 2019 and a backup script you hope still runs. FerrumNix is my attempt to bring all of that together again.

It is a small cloud for your own server: your files, your paperwork, your notes, your music, your mail and calendar, in one place, with one sign-in and one search. It runs in the browser, feels at home on the phone as much as on the desktop, and it belongs to you, not to a company somewhere.

FerrumNix is a sibling of [FerrumPix](https://github.com/Bitpainter75/FerrumPix) and [FerrumKix](https://github.com/Bitpainter75/FerrumKix), and [FerrumTix](https://github.com/Bitpainter75/FerrumTix) is its plugin for looking after servers. Like them it started as a private project, built exactly the way I wanted such a tool to work, for me, my family and a few friends. It is free and open source for anyone who finds it useful. It is also young, so expect rough edges.

To be transparent: yes, I use AI to support my development workflow. AI also helps me with translation. However, it still requires a massive amount of manual work, architecture planning, and debugging. I am currently investing a lot of time. A ton of passion, unique ideas, and genuine hard work went into this project.

## What it feels like

**You open it and see your day.** The overview shows what is waiting: letters that arrived in your inbox, a new release of a project you follow, the next appointments and birthdays, whether last night's backup worked. If you like, a clock, the weather, a sticky note and a calculator sit next to it. You choose the tiles and how many columns they get.

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/overview.png" alt="The overview with search, inboxes, appointments, mail and weather" width="900"></p>

**Your files stay files.** Everything lives in ordinary folders on your disk. Everyone has a space of their own, there are shared folders for the household, and folders that already exist on your NAS can simply be added and stay where they are. Upload by dropping things into the window, look at photos, videos, PDF and text right in the browser, edit text documents and spreadsheets there too, draw diagrams, share a folder with your partner or send a link to someone without an account, with a password and an expiry date if you want. If you grew up with a two-pane file manager, switch to two panes and copy with F5.

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/files.png" alt="Files with selection and details" width="900"></p>

**Paper gets sorted almost by itself.** Drop a scan into your inbox, or let FerrumNix pick up mails from a folder in your mailbox and turn them into a PDF that looks like the original. Text recognition makes everything searchable, and your rules suggest who sent it, which tags fit, the date and where it belongs. You confirm with one click, and the document lands in a folder like `Insurance/2026/Car`. If you later change the sender's name, the files move along.

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/docs-inbox.png" alt="A document in the inbox with suggested sender, tags and storage path" width="900"></p>

**Notes become a wiki, and a wiki becomes a website.** Any folder of Markdown pages can be a wiki with a page tree, a table of contents and editing right in place. Paste a screenshot and it is there. Every saved state is kept. And if you want to show your travel diary or a how-to to others, publish the wiki under an address of your choice, public, with a password or only for people with an account.

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/wiki.png" alt="A wiki with page tree and table of contents" width="900"></p>

**Mail, contacts and calendar, together.** Read and write mail straight from your own mail server, safely and without tracking pixels. Save an attachment into your files with one click, turn a mail into an appointment, answer invitations. Contacts and calendars sync with your phone and Thunderbird, you can share a family calendar, and calendars from elsewhere (Google, Outlook, iCloud or any .ics address) show up next to your own.

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/calendar.png" alt="The calendar week view" width="900"></p>

**Books and music on every device.** Your e-books open in a reader that remembers where you stopped, on every device. Your music folders become an album library with a player that keeps playing while you move around the app, with media keys, playlists, ratings and every common format. A Lyrion Media Server can be connected too.

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/music-album.png" alt="An album in the music library" width="900"></p>

**Shopping lists.** Shared by the whole household, with your own products, photos and prices, barcode scanning, and usable in the shop without a connection.

**The little things.** Bookmarks for every browser and your phone, kept in sync. A watch on GitHub projects that fetches new releases into a folder for you, and on web pages that tells you when something changes. Notifications on your phone. Files, wikis and your mail inbox available offline on the train.

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/phone-overview.png" alt="Overview on the phone" width="250">&nbsp;&nbsp;<img src="https://ferrumpix.app/cloud/en/images/phone-files.png" alt="Files on the phone" width="250">&nbsp;&nbsp;<img src="https://ferrumpix.app/cloud/en/images/phone-mail.png" alt="Mail on the phone" width="250"></p>

**Backups you can trust.** Administrators back up the server with Borg, to a Hetzner Storage Box, another SSH server or a local disk. FerrumNix checks the backups regularly, tries a test restore now and then, and there is a step by step guide to get your data back even if FerrumNix itself is gone.

**From your files to your web server.** Administrators can transfer a folder, for example the files of a website, to a web server over SFTP with one click, see a preview of what changes first, or let it happen at a fixed interval.

**Your servers, too, if you like.** [FerrumTix](https://github.com/Bitpainter75/FerrumTix) is a plugin for FerrumNix that keeps an eye on your Linux servers, NAS and containers: updates, history, alerts, Docker, Proxmox and a terminal in the browser. It runs in a container of its own, so you only add it if you want it (see [Plugins](#plugins)).

<p align="center"><img src="https://ferrumpix.app/cloud/en/images/linux-servers.png" alt="FerrumTix: servers with state, updates and usage" width="900"></p>

It comes in English, German, Dutch, French, Spanish, Italian, Portuguese, Polish, Danish and Swedish, in five themes with your choice of accent color.

## Manual

A full manual in English and German, with a chapter for every part of FerrumNix, is online at **[ferrumpix.app/cloud](https://ferrumpix.app/cloud)**

## Getting started

FerrumNix runs as a single container. With Docker Compose:

```
docker compose pull
docker compose up -d
```

Then open `http://<server>:8080` and create the administrator account. Right after that you scan a QR code with your authenticator app and get ten recovery codes for the day your phone is not at hand. Keep them somewhere safe.

A few things worth setting in `docker-compose.yml`:

- `PUID` and `PGID`: the user and group FerrumNix runs as, so new files belong to the right account.
- Behind a reverse proxy with HTTPS (needed for push notifications, phone sync and installing it as an app): `FERRUMNIX_SECURE_COOKIES` and `FERRUMNIX_TRUST_PROXY` to `true`, and `FERRUMNIX_PUBLIC_URL` to the address people use from outside. The terminal of the FerrumTix plugin additionally needs the proxy to pass on websockets (in DSM: **Custom Header**, **Create**, **WebSocket**).

Everything else, from the name of your installation to the trash and share links, is set in the app under Settings.

### On a Synology

`docker-compose.synology.yml` is a ready template for the Container Manager: data under `/volume1/docker/ferrumnix`, your shared folders mounted so you can add them in the app, and HTTPS through the reverse proxy of DSM. Set `PUID` and `PGID` to the account that owns your shared folders (`id <account>` on the NAS shows them). Under `dns`, enter the LAN address of your router or DNS server: if the NAS itself runs the DNS server, the container cannot reach it otherwise, and backups to a storage box, mail and update checks fail with a connection error.

### Plugins

Plugins are separate programs that run in their own container next to FerrumNix and add tasks outside its core, such as looking after your Linux servers. You only install what you need; without plugins nothing changes. `docker-compose.ferrumtix.yml` adds the first one, [FerrumTix](https://github.com/Bitpainter75/FerrumTix), to your setup:

```
docker compose -f docker-compose.yml -f docker-compose.ferrumtix.yml up -d
```

Read the pairing code with `docker compose -f docker-compose.yml -f docker-compose.ferrumtix.yml logs ferrumtix` and pair the plugin under Settings, Plugins with the address `http://ferrumtix:8080`. The manual explains the rest in the chapters "Plugins" and "FerrumTix".

## Keeping your data safe

FerrumNix holds things you do not want to lose, so a few words on how it protects them.

**Your files are never locked in.** They are ordinary files in ordinary folders. If FerrumNix disappeared tomorrow, they would still be there.

**Back up `data/secret.key`.** Mail passwords, the secrets of the second factor and backup passphrases are encrypted with this key. Without it, they cannot be read after a restore. A backup plan with "Back up FerrumNix itself" includes it. Every night FerrumNix also writes a copy of its database (Settings, Backup).

**Updates carry your installation along.** To update:

```
docker compose pull
docker compose up -d
```

When a new version needs to change the database, FerrumNix first saves a complete copy of it to `data/backup/pre-update/` and only then converts it. If that copy cannot be written, it does not start at all instead of risking anything. The last five copies are kept. An older version refuses to open a database that a newer version has already converted, so nothing is damaged by accident.

**Going back to an older version** works with that copy: stop the container, replace `data/ferrumnix.db` with the copy from `data/backup/pre-update/` (and delete `ferrumnix.db-wal` and `ferrumnix.db-shm` next to it), pin the older image version in the compose file and start again. Changes made after the update are lost that way, so think of it as an emergency exit.

While you are trying FerrumNix out, it is a good idea to add folders from your NAS rather than moving your only copy into it, and to keep your usual backup running for a while.

## When something goes wrong

**Something hangs?** FerrumNix keeps an eye on itself: when it gets stuck it writes a report to `data/logs` and tells the administrators. You find these reports under System, and in the settings you can switch on a detailed log. If the page does not answer at all, `docker kill -s USR1 ferrumnix` saves a report without stopping anything.

**Locked out?** If the phone with the authenticator app is gone, sign in with one of your recovery codes. If the password is lost or no code is left, run this on the server, with your `PUID` and `PGID`:

```
docker compose exec -u 1000:1000 ferrumnix ferrumnix reset-access <username>
```

The account gets a new password, shown once, and sets up the second factor again on the next sign-in.

If you still know the password but neither the authenticator app nor a recovery code gets you in, reset only the second factor instead. The password and the password vault stay as they are:

```
docker compose exec -u 1000:1000 ferrumnix ferrumnix reset-2fa <username>
```

The allowed networks of plugins can be changed under Settings, Plugins from anywhere with a code of your second factor. To put the list back to private networks on the server instead:

```
docker compose exec -u 1000:1000 ferrumnix ferrumnix reset-plugin-networks
```

## License

AGPL-3.0, see [LICENSE](LICENSE). If you run a changed version of FerrumNix for others, you have to offer them its source code.
