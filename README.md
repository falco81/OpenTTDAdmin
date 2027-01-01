# OpenTTDAdmin

Web administration for an OpenTTD dedicated server, with the real game running live in the browser.

## Features

* **Live game**: the OpenTTD client itself in the browser, as a spectator or playing for any company
* **Admin panel** over the live game: every page of the interface beside the running game, with a first page of quick
  actions for players and companies. The button above the game or Alt+Q opens it, in full screen too
* **Map**: the whole map in the real graphics of the game, with operations on the right mouse button
* **Overview**: server state, start, stop, restart, pause, save
* **Status**: performance of the game and of the server, with charts for up to 90 days
* **Players**: everybody who has ever been on the server, with visits, addresses, names, chat and incidents, search,
  notes, roles, kick, ban, move, rename and the companies they may join. Chat and events
  searches everything that was said and done: by words, time, player and kind, with what happened around it. The server
  can show a role in the game as a tag in front of the name, for example `[Admin] Falco`
* **Companies**: money, loan, name, colours, vehicles, passwords, access, development over 90 days, delete
* **World**: towns, industries, stations, signs, land
* **Server rules**: words for players and rules that the server keeps by itself, such as what happens to abandoned companies
* **Messages**: newspapers, windows and chat, templates with colours and pictures in a visual editor, and automatic messages
* **Chat** with players in both directions, with history
* **Game settings**: more than 300 settings with descriptions, for the running game and for new maps
* **Mods**: catalogue of OpenTTD, own files, order and settings, for new maps and as an experiment for the running game
* **Add-ons**: computer players, game scripts, scenarios and height maps from the same catalogue, with their settings
* **Saved games**: save, load, upload, download, delete, new map
* **Backups** of everything, locked with a password, to other servers or a folder, by a schedule, with restore
* **Console**, record of administrator actions, server log, administrator accounts
* **Updates** from the web interface, signed and with automatic return to the previous version
* English and Czech, switched instantly without reloading

## Requirements

* AlmaLinux 9 or newer (or Rocky Linux, RHEL) on x86_64, with systemd and access to its package repositories.
  A minimal system is enough, the installer adds everything that is missing
* OpenTTD 16.0 dedicated server running as a systemd service under its own user, or no OpenTTD at all:
  OpenTTDAdmin then installs it
* About 100 MB of free memory plus MariaDB, and about 300 MB more while somebody looks at the map

The live game and the map need exactly the OpenTTD version of the server. The package has them for 16.0, for another
version the server can build them itself, see below.

## Installation

Download the newest package from the directory [release](release), then as root:

    tar xzf OpenTTDAdmin-VERSION.tar.gz
    cd OpenTTDAdmin-VERSION
    ./install

The installer asks for the web address, the OpenTTD directory, the first administrator and the
firewall. It installs nginx and MariaDB, creates the database and a self-signed certificate,
and starts the service `openttdadmin`. It can be run again if it was interrupted.

    ./install --help       all options
    ./install --upgrade    offline upgrade, see below

### Server without OpenTTD

When the directory has no OpenTTD in it, the installer offers to prepare the server for it. It creates the user `openttd`,
the directory `/opt/OpenTTD` with the script `server-process.sh`, and the service `openttd`. Then open **Updates** and
press **Install OpenTTD**. The server needs access to `cdn.openttd.org`. The same without the web, with standard settings:

    systemctl start openttdadmin-game-update@16.0

After every start the service goes on with the newest complete saved game, and makes a new map if there is none. The game
is saved when it stops and every ten minutes. An existing configuration and saved games in the directory are kept.

### Firewall

The installer uses iptables with the rules in `/etc/sysconfig/iptables` and `ip6tables`. If firewalld is running, it asks
whether to replace it. All ports on which SSH listens stay open; add other ports of your own to these files, for example:

    -A INPUT -p tcp -m state --state NEW -m tcp --dport 8443 -j ACCEPT

An iptables firewall that already runs is kept and gets only the missing rules.

## Updates

### From the web interface

Open **Updates** and press **Check for updates**. All newer versions are offered with their changes.
The game server keeps running and players notice nothing. The server needs access to the internet
(HTTPS to `raw.githubusercontent.com`). A new release can take about five minutes to appear.

The page also contains the address of the release directory. Change it only if the releases move.

Every release is signed with an Ed25519 key. The public key is part of the installed program, and
nothing is installed unless the signatures of the list of releases, of the package and of the
checksums inside it are valid.

Updates from the web interface are available since version 1.2.0. Upgrade older versions by hand once.

### By hand, offline

Unpack the new package and run as root:

    ./install --upgrade

It asks nothing and does not check the signature, only whether the package is complete. This way
always works, also after the release key has been replaced. To check a package yourself:

    openssl pkeyutl -verify -rawin -pubin -inkey src/release.pub \
        -in OpenTTDAdmin-VERSION.tar.gz -sigfile OpenTTDAdmin-VERSION.tar.gz.sig

Both ways keep settings, database, certificate and administrators. The previous program, database and
system files are backed up first and restored if anything fails.

### Regular checks

The page **Updates** can look for new versions of OpenTTDAdmin and of OpenTTD every day or every week. New versions
appear as a number in the menu. Nothing is installed without a click. The checks are off by default.

## Upgrading the OpenTTD server

The page **Updates** also offers the newest stable release of OpenTTD. The server needs access to
`cdn.openttd.org`. The upgrade runs as the user of the game server, not as root, in this order:

1. Download the official package and compare its size and SHA-256 checksum with the list of openttd.org.
   OpenTTD does not sign its releases, so this relies on the HTTPS connection to openttd.org
2. Start the new program for a test
3. Save the running game, let the new version check the save, and write a backup with the save, the configuration and
   the current program to `backup/` in the OpenTTD directory. The backup is read back and compared. **Without a
   complete backup the upgrade ends here**. When places are switched on the page Backups, a backup is sent to them
   too, and the upgrade goes on only when it has reached all of them
4. Tell the players, wait 20 seconds, save again and stop the game
5. Replace the program files. Saves, NewGRFs, scripts and other files of your own stay
6. Start the game and check that the new version goes on with the same game. If the service starts
   another one, the saved game is loaded

If step 5 or 6 fails, the previous program, configuration and game come back. Saves written by the
failed version are moved to `backup/`, because the old version cannot read them. An upgrade interrupted by a power
failure is undone when OpenTTDAdmin starts. The last three backups are kept.

All players need the same version as the server. The live game and the map are made for one version of
OpenTTD too, see the next part.

### Live game and map for another version

The live game and the map are OpenTTD with small changes. A package of OpenTTDAdmin has them for one version. For another
one press **Build** in the part *Live game and map* of the page Updates, before the upgrade or after it. The server then

1. installs compilers from the repositories of the system (`dnf`, the only step that runs as root, with a fixed list),
2. downloads the official source of that version and checks it with the checksum of the release,
3. downloads the version of Emscripten which that source asks for,
4. applies the changes, compiles the map and the live game, and tries the result.

The new files are used only after the test and only with that version of the game. They are in
`/var/lib/OpenTTDAdmin/client/VERSION`. A build needs 4 GB of free disk space and 1.5 GB of free memory. The working
files are deleted at the end, the compilers from the system stay. It runs with the lowest priority, so the game goes first, and
when memory runs out, the build ends and not the game. The switch *Build by itself* starts it after every upgrade.

The server needs HTTPS access to its package repositories, `cdn.openttd.org`, `github.com` with `codeload.github.com`, and
`storage.googleapis.com`. A larger release of OpenTTD may change the places that OpenTTDAdmin changes too. The build then says
so, the current files stay, and an update of OpenTTDAdmin is needed. The log is in

    journalctl -u 'openttdadmin-client-build@*'

To restore a backup by hand, stop the game, unpack the archive in the OpenTTD directory and start the game:

    tar -xzf backup/openttd-VERSION-DATE.tar.gz

## Backups

The page **Backups** makes one file with everything that is needed to build the server again:

* the database of OpenTTDAdmin: settings, administrators, passwords of companies and history
* the configuration and the start script of the OpenTTD server
* the running game, saved at that moment, the other saved games and the add-ons. Autosaves only if switched on

The programs, the HTTPS certificate with its key, the firewall and the users of the system are not in it.

**Password.** Every backup is locked with AES-256 before it is written anywhere. Nobody can open it without the
password, so keep it outside this server too. A changed password is used for new backups, older ones keep theirs.
The format is the one of `openssl enc`, a backup can be opened without OpenTTDAdmin.

**Places.** A folder on this server, SFTP, SCP, FTPS, FTP or a Windows share (SMB, needs the package `samba-client`).
Each place can be tried before it is saved. SSH servers are recognized by their key, FTPS servers by their
certificate, and nothing is sent when it has changed. Stored passwords and keys are encrypted in the database with
`/var/lib/OpenTTDAdmin/backup/secrets.key`.

The folder `/var/backups/OpenTTDAdmin` is prepared for backups on this server. Another folder must belong to the
user of the game server. Outside of `/var/backups`, `/srv`, `/mnt` and `/media` the services need a permission too:

    systemctl edit openttdadmin.service
    systemctl edit openttdadmin-game-update@.service

    [Service]
    ReadWritePaths=/data/backups

A folder on this server is lost together with its disk. Send the backups to another server too.

**Schedule.** Every day or every week. A backup missed or interrupted by a restart is made again. If a backup or a
check fails, the menu shows an exclamation mark.

**Restore.** Use *Restore from a file* or *Backups there*. OpenTTDAdmin, the game server or both can be restored.
The current state is saved to `/var/lib/OpenTTDAdmin/backup/before-restore` first, the last three are kept. When the
server does not go on with the restored game, the previous state comes back. From the command line, as root:

    /opt/OpenTTDAdmin/bin/openttdadmin restore FILE          shows what is in the backup
    /opt/OpenTTDAdmin/bin/openttdadmin restore FILE --yes    restores it

A file `RESTORE.md` with the steps for a new server lies next to every backup.

## Certificate

Replace these files and reload nginx:

    /etc/OpenTTDAdmin/tls/server.crt    certificate including intermediate certificates
    /etc/OpenTTDAdmin/tls/server.key    private key
    systemctl reload nginx

## Administration

Create an administrator or reset a forgotten password:

    /opt/OpenTTDAdmin/bin/openttdadmin set-password NAME

Type the password and press Enter. Service and log:

    systemctl status openttdadmin
    journalctl -u "openttdadmin-update@*"
    journalctl -u openttdadmin

## Editing companies and the world

OpenTTD has no console commands for this, so a small game script (`game/OpenTTDAdmin` in the
OpenTTD directory) carries the changes out. A running game cannot start a script. Therefore press
**Turn on editing** on the page Companies once per map: the game is saved, the script is added to the
save, and the game is loaded again. Players are disconnected for a moment. The script stays part of
the game, also after restarts, and changes nothing on its own. A game that already uses another
game script cannot be edited. Building and changing land costs the companies nothing.

Changes are carried out in the running game at once and all players see them. Nothing is loaded from
a save, so nobody loses progress. The game goes back only when a save is loaded on the page Saved
games.

## Messages

**Send**: a newspaper, a window that stays open until the player closes it, or plain chat, to everyone, one company
or one player (a newspaper cannot go to one player). Choose a template and see the message before it is sent.

**Templates** are edited straight in a picture of the newspaper: four fonts and the colours of the game, its icons of
vehicles, pictures and big lettering made of characters. `{text}` marks the place of the message, other values such as
`{server}`, `{player}` or `{year}` are filled in when it is sent. The game does not allow own images.

**Automatic** messages are sent by the server when something happens. All are off at first. Each has a text (or more,
which take turns), a template, a way and conditions: number of players, delay, how often at most.

* Players: connected, first visit, left, number of players reached, a word written in the chat
* Companies: founded, value or number of vehicles reached, new leader, in debt, bankrupt, closed
* World: results of the year, a certain year, population of a town
* Contest and new map: a contest starts, a contest has a winner, a rule is going to start a new map
* Times: every so many minutes, at a time of chosen days, a day of the year
* Server: stopping or restarting from the web interface, slow game, paused, going on

The text of every message can lie on the left, in the middle or on the right. Windows of the game cannot scroll, so a
long text comes in up to six windows, and closing one shows the next. The preview shows them as the server lays them out.
The chat is always on the left.

Newspapers and windows need editing to be on. A game loaded before version 1.8.0 has to be saved and loaded once, the
page offers it. Until then, and in a paused game, messages go to the chat. The message about a pause is sent
just before the button Pause game stops the game, so it can have a style too.

## Server rules

The page **Server rules** puts together ready sentences, own rules and rules that the server keeps by itself. All that
are switched on make up one text in English, Czech or both, which every message can contain as `{rules}`. One switch puts
it into the message for the first visit, for every connection or for the answer to `!rules` in the chat.

| Group | What the server can do by itself |
|---|---|
| Abandoned companies | open them when the owner is away, give them to the first player without a company, make room on a full server, delete them, delete companies without vehicles, spare big companies, tell owners who come back how little time was left |
| Players | limit companies per player, give a starting bonus (needs editing), insist on a name other than Player, change names that look like the team of the server, warn about changing the name too often, disconnect long-time spectators, keep places for regular players, show the welcome to administrators in the live game |
| Chat | warn about rude words and flooding, then disconnect, explain how to write commands privately |
| Votes | let players vote to disconnect somebody (`!votekick NAME`) or to pause the game (`!votepause`), answered by `!yes` or `!no` |
| Contest and new map | repeat a contest of companies every day, week or month, with a prize if wanted (needs editing), and replace the map in a certain year, after years of the game, after real days or when a company reaches a value |

* Everything is off at first. Days are real days and only count while the game server and OpenTTDAdmin run.
* The owner is everyone with permanent access to a company. Connecting to the server is enough to be back.
* A company that is taken over is locked at once. The new owner gets permanent access, all older access and the password
  are removed. Players who already have a company cannot take one.
* Protected companies and computer players are left alone, and so is a company with somebody inside.
* The game is saved as `before-rules-DAY` before a rule deletes an abandoned company. If the save fails, nothing is deleted.

* A vote needs the chosen share of all players without the one it is about. One address has one voice, and only players
  who were on the server for a while before the vote have one. At least 3 voices are needed to disconnect somebody, so
  two players cannot throw each other out. After a failed vote the player is left alone for a while, and who has voted
  somebody out has to wait before the next vote. Players with a role cannot be voted out, and a pause by an administrator cannot be ended by players. A pause that was voted for ends by itself.
* A contest is counted by the server and goes on after a restart. Its first three stay on the page.
* The next map is a new random one, made with the settings and mods of new maps, or it starts from a saved game that you
  choose. Settings of new maps are right below the rules. The running game is saved first, as `before-new-map-DATE-TIME`
  or under a name of your own. Without that save the map stays, and also when the chosen saved game is missing.
* The rule can keep the name of the server up to date: `{restart}` in it becomes for example `map restart in 2050`, or
  `no map restart` while the rule is off.

## Mods

Mods are NewGRF files: vehicles, industries, houses, rails and other things added to the game. The page has four parts:

* **Installed**: files in `newgrf/` and `content_download/newgrf/` of the game. Switches say whether a mod is used by new
  maps and by the running game, and each mod has its settings there. Own `.grf`, `.tar` and `.zip` files can be uploaded.
  A mod that the running game uses cannot be deleted.
* **Catalogue**: BaNaNaS, the official catalogue of OpenTTD, in categories and only with mods for the version of the
  server. Install downloads a mod with everything it needs and switches it on. The server needs access to
  `content.openttd.org`, port 3978.
* **New maps**: the order of mods for every map made with the button New map. The list is tried on a small map in a
  separate copy of the game when it is saved.
* **Running game** (experimental): OpenTTD cannot change mods while it runs. The game is therefore paused and saved, a
  separate copy of OpenTTD changes the mods and tries the result, and the server loads it. Players are disconnected
  for a while. If the server does not keep the changed game running, the previous one is loaded again. It also stays
  among the saved games as `before-mods`. This needs a server with the same version of OpenTTD as this package.

The catalogue has no pictures of mods. The server draws them from the mods and keeps them in `/var/lib/OpenTTDAdmin/mods`.
Mods over 3 MB are downloaded for this only when their details are opened. The page Updates can
draw all missing ones at once, also regularly by a plan. Each mod is downloaded for it and then deleted.

New versions of mods are found with **Check for updates**, or regularly by the plan on the page Updates. An update keeps
the settings of the mod. The old file stays on the server, because older saved games may need it.

The details of every item have the description and the readme that its author has written. A readme is inside the package, so
a package up to 3 MB is downloaded for it when somebody opens the readme, a larger one after a click.

### Computer players, game scripts, scenarios and height maps

The same page installs them with the libraries and mods that they need. The switch at the top changes the kind.

* **Computer players** found their own companies. Start and stop them at any time, nobody is disconnected. The page
  New maps lists those that begin in every new map, in which order and how many minutes apart.
* **Game scripts** set goals or change the economy. A map runs only one. OpenTTDAdmin has its own for editing the map and
  for messages in newspapers and windows, so these do not work with another script. A change in the running game saves it
  and loads it again.
* **Scenarios** are finished maps. Starting one ends the running game, which is saved first as `before-load`.
* **Height maps** are pictures from which the game makes a landscape. The size of the map, its rotation and the highest
  mountain are chosen at the start.

The rule New map by itself on the page Server rules can start from a scenario or a height map too. Pictures, checks for
updates and their plans cover all kinds.

Every player needs the same mods. The game offers to download the ones from the catalogue when connecting. Other files
have to be given to the players in another way, and they are marked. The live game on the web gets all of them from the server.

## Status

The server is measured every 10 seconds, and the average of each minute is kept for 90 days. The most
important figure is the **game speed**. OpenTTD computes the game in one thread, so it can be slow
although the processor of the server has cores to spare. If computing one tick takes longer than the
limit, about 27 ms, the game slows down for everybody. The list of what the game computes shows the cause,
usually trains or road vehicles. While the game is paused or stopped its figures are not measured, and
the charts have a gap there.

**Export data** downloads a ZIP file with all measurements, settings of the game, numbers of vehicles, processes and
logs, made to be given to somebody who looks for the cause of a problem. Passwords, keys and network addresses are
left out, names of players and their chat stay in the logs. The running game is added only when you tick it.

## Who may join a company

Since OpenTTD 15 a company accepts only players whose key it has stored. All others see a padlock,
even if the company has no password. There are four ways to let players in, all on the page Companies
or Players:

* **Access** of a connected player: tick the companies, access is then stored for this player
* **Add by key** for a player who is not connected
* **Password**, which players enter in the chat, see below
* **Open to everyone**: every player gets access when connecting, and the padlock disappears.
  Locking the company again takes back only the access that came from this. The web service must be
  running for new players to get in.

The list of players with access tells permanent access from access that exists only while the company
is open. Each key can be shown in full, copied, removed or made permanent. Keys of connected players
are also on the page Players.

Whoever founds a company gets access to it from the game.

### Access by key

A player who is not connected can be given access to a company with the public key. It is in the file
`secrets.cfg` on the computer of the player (Windows: `Documents\OpenTTD`), on the line
`client_public_key`. The line `client_secret_key` must stay secret. For a connected player no key is
needed, tick the companies on the page Players.

### Company passwords

OpenTTD 15 removed company passwords, access is granted to the key of a player instead. OpenTTDAdmin
brings passwords back through the chat. A player presses Ctrl+Shift+Enter in the game, which writes to
the server only, and types:

    !join NUMBER PASSWORD       join a company, access is then stored for this player
    !password NEW NEW           set the password of the own company
    !votekick NAME              start a vote to disconnect a player, if the rule is on
    !votepause                  start a vote to pause the game or to go on, if the rule is on
    !yes, !no                   answer a vote (also !ano, !ne)
    !contest                    the ranking of the running contest (also !soutez)
    !help                       show the commands

After 8 wrong passwords within 10 minutes further attempts from that address are refused.

## How it works

    browser --https--> nginx --> openttdadmin (127.0.0.1:8090) --> OpenTTD admin port 3977
                                     |                         \-> OpenTTD game port 3979 (live game)
                                     \-> MariaDB (local socket)

* The admin password is read from `secrets.cfg` of OpenTTD, so it is never stored twice.
* Settings changed for the running game are stored in MariaDB and restored whenever the game server
  starts or loads another game. Settings marked "stored" are kept this way. Click the mark to stop it.
  A value changed elsewhere, for example in the console, returns to the stored one at the next start.
* Settings for new maps are kept by OpenTTD in `openttd.cfg`.
* Before another save is loaded, the running game is saved as `before-load`. Incomplete files are
  refused, because OpenTTD would silently start a new random map.
* The map is drawn by a second copy of OpenTTD (`renderer/openttd`) from a fresh save of the running
  game. It opens no network port and ends 15 minutes after the last visit.
* The service runs as the user of the game server. A polkit rule lets it start, stop and restart
  only that one service, and start its own updates.
* An update runs as root in the unit `openttdadmin-update@VERSION.service`. The web service passes only
  the version number, the unit downloads and verifies the release itself.
* History is kept for 90 days (companies) and one year (chat and administrator actions).

## Security notes

* Only signed-in administrators can use the interface, including the live game. Every administrator
  has full control over the game server, including its console.
* Passwords are stored as Argon2id hashes. Repeated failed sign-ins are blocked for 10 minutes.
* Company passwords are readable by administrators and therefore stored in clear text in the database.
  They also pass through the system log of the game when players type them. The web hides them there.
* Every time an administrator displays a stored server password, this is recorded.
* Keep the admin port 3977 closed in the firewall.
* A join password set in the interface is passed through the game console and appears in the system log.
* Players in the browser client share the address 127.0.0.1, so they can be kicked but not banned.

* Flags at addresses come from the database `user-country` of [ip-location-db](https://github.com/sapics/ip-location-db).
  The server downloads it from GitHub every week (**Updates**, **Countries of players**) into `/var/lib/OpenTTDAdmin/geo` and
  checks its SHA-256 checksum. Addresses are looked up on the server only. The country is an estimate.
* The history of players keeps names, public keys, addresses, times of visits and the chat for one year. The period can be
  changed and everything deleted on the page Players under **Stored history**. These are personal data: tell your players
  about it. Backups contain them too, and still do after they are deleted here.
* The game does not pass on private messages between two players and the chat inside a company, so they are not recorded.
* Roles of your own and **powers in the game** are on the page Players under **Roles**. OpenTTD gives advantages to companies
  only, so the company the player is in has them, together with everybody else in it. Powers of a player have priority over
  those of the role. **Invincible company** also covers companies of an absent player with permanent access.
* Powers need editing to be on, with the game script of version 1.24.0 or newer. With another game script they do not work.
* The role **Server admin** gives a player the console of the game server from inside their game (`rcon * "command"`), without
  a password. It belongs to their key (`rcon_authorized_keys`). Moderators can only kick, ban and pause with commands in the chat.

## Files

    /opt/OpenTTDAdmin                             program and web files
    /etc/OpenTTDAdmin                             configuration and certificate
    <OpenTTD directory>/game/OpenTTDAdmin         game script for editing
    /etc/nginx/conf.d/OpenTTDAdmin.conf           web server
    /etc/systemd/system/openttdadmin.service      service
    /etc/systemd/system/openttdadmin-update@.service   updates
    /var/lib/OpenTTDAdmin                         state of the last update
    /etc/polkit-1/rules.d/50-OpenTTDAdmin.rules   permission to control the game server

## Development

    cd src && go vet . && go test .     tests of the web service
    ./build.sh                          unsigned package in dist/
    tools/release.sh --help             signed release in release/

`client/README.md` and `renderer/README.md` describe how to compile the two OpenTTD programs.
`build.sh` takes them from the newest package in `release/` when they are not there.

## Removal

    systemctl disable --now openttdadmin
    rm -rf /opt/OpenTTDAdmin /etc/OpenTTDAdmin /var/lib/OpenTTDAdmin /etc/systemd/system/openttdadmin*.service \
           /etc/polkit-1/rules.d/50-OpenTTDAdmin.rules /etc/nginx/conf.d/OpenTTDAdmin.conf
    systemctl daemon-reload; systemctl reload nginx
    mariadb -e "DROP DATABASE openttdadmin; DROP USER 'openttdadmin'@'localhost'"

Also remove `game/OpenTTDAdmin` from the OpenTTD directory (games then continue without editing) and
the lines marked `#OpenTTDAdmin` from `/etc/sysconfig/iptables` and `ip6tables`.

## License

MIT, see [LICENSE.md](LICENSE.md). The included parts of OpenTTD and OpenGFX stay under the GNU General
Public License, version 2, see [THIRD-PARTY.md](THIRD-PARTY.md). A package also contains the complete
source in the directory `source`.
