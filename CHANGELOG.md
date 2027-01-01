# Changelog

## 1.25.3 (2027-01-01)

* Players: addresses of the local network have an icon of a house in place of an empty flag

## 1.25.2 (2027-01-01)

* Pages no longer flicker while the game runs: Players, Companies, Overview and the quick panel are drawn again only when
  something they show has changed, not with every new date in the game. A scrolled list of players stays where it is
* Players without a known address have no empty flag

## 1.25.1 (2027-01-01)

* Players: flags, addresses, countries and roles are in columns below each other, also on a phone. Addresses without
  a known country have an empty flag

## 1.25.0 (2027-01-01)

* Players: flags of countries at IPv4 and IPv6 addresses, in the list, on the card of a player, at visits and at banned
  addresses. Searching also finds the name of a country
* Updates: the database of countries is downloaded and updated by itself every week, at another time or only by hand.
  It is stored on the server and addresses are never sent anywhere

## 1.24.0 (2026-12-29)

* Players: own roles with a name, a description, a tag and rights: the rules do not apply, commands in the chat
* Powers in the game for roles and for single players: unlimited money, invincible company, loved by towns, all vehicles
  and popular stations. They switch on when the player is in a company and off when they leave. The running map has to be
  saved and loaded again once, with the button on Players, Roles
* Companies with powers do not take part in the contest, in messages about the richest company and in the value that
  starts a new map
* Warnings of players: reset a single one, all of a player or those of everybody. The numbers follow the current rules, also
  after a limit was lowered. Resetting changes of the name also forgets the changes counted so far

## 1.23.0 (2026-12-28)

* Updates: the server can build the live game and the map for another version of OpenTTD from its official source, before
  the upgrade of the game or after it, with a progress bar and a button to stop. It can also start by itself
* A build has the lowest priority, is tried before it is used, and leaves the current files in place when it fails
* Live game: the interface always starts at 100 %, change it in the options of the game
* Live game: a notice when it is made for another version of OpenTTD than the server runs
* Updates: the steps of an update no longer overlap on a phone and the numbers of the coming ones can be seen

## 1.22.0 (2026-12-28)

* Mods and add-ons: the catalogue now has computer players, game scripts, scenarios and height maps too. They are installed
  with everything they need, have forms for their settings and are used in the running game or in new maps
* Computer players start and stop in the running game without disconnecting anybody
* Scenarios and height maps have pictures, start with one click and can be the next map of the rule New map by itself
* Details of every mod and add-on: the description of the author, the readme from the package and the settings
* Checks for updates and drawing of pictures cover all kinds, also by a plan
* Installed mods: switches and buttons are in the same columns
* Live game: names in Cyrillic, Greek, Chinese, Japanese, Korean and other alphabets are shown instead of question marks

## 1.21.0 (2026-12-26)

* Live game: an admin panel over the game with every page of the interface and a first page of quick actions. Open it
  with the button above the game or Alt+Q, change its width, side or let it cover the whole game
* Full screen keeps the admin panel, questions and notices in reach

## 1.20.1 (2026-12-26)

* Live game: only the cursor of the game is shown over the game, the arrow of the computer is hidden there

## 1.20.0 (2026-12-26)

* New map by itself: it can also come after years of the game or after real days on one map, start from a saved game
  instead of a random map, and save the old game under a name of your own
* Settings of the next map are on the page Server rules, too
* The name of the server can say when the map restarts and changes together with the rule
* When a new map fails, it is in the log of the rules and tried again after an hour

## 1.19.2 (2026-12-26)

* Numbers of lists in messages are aligned to the right, so that the texts of 1 to 9 and of 10 and more start below each
  other

## 1.19.1 (2026-12-26)

* Messages on the left or right are laid out for every scale of the interface: straight at 225 % or 300 %, within a few
  pixels elsewhere. The game rounds the width of every letter
  and moves some pairs of letters together, so lines were shifted for example at 225 %
* Votes to disconnect a player are safer: at least 3 voices are always needed, one address has one voice, only players
  who were here for a while before the vote have one, the number of voices needed does not sink when players leave, a
  player whom a vote has kept is left alone for a while, and who has voted somebody out has to wait before the next vote

## 1.19.0 (2026-12-26)

* Messages: the text of every message can lie on the left, in the middle or on the right. The preview shows it exactly as
  the server lays it out. Long texts come in several windows, because windows of the game cannot scroll, and keep the
  look of the template
* New rules, all off at first: votes of players to disconnect somebody or to pause the game, a repeated contest of
  companies with winners and a prize, a new map in a certain year or at a certain company value, places for regular
  players, a notice for owners who come back, a hint about private commands, a preview of welcomes and warnings for
  administrators in the live game
* New automatic messages: a contest starts, a contest ends, the map is ending
* Fixed: now and then a new player did not get the message for the first visit
* Windows of messages are laid out separately for the live game on the web, which has other letters, and big pictures
  made of letters are cut to fit into them
* History of players: names given by the server and tags of roles are recorded

## 1.18.0 (2026-12-26)

* New rule **Changing the name often**: who changes the name more than 3 times in 10 minutes is warned and then
  disconnected, also when coming back under another name. The number and the time can be chosen, the disconnection can
  lead to an automatic ban. Names changed by the server or an administrator do not count

## 1.17.0 (2026-12-26)

* New rule **Names like the server team**: players without a role cannot be called Admin, (Moderator) Bob, Adm1n or like
  a player with a role. The server changes such a name and warns the player, then disconnects who goes on. The words, the
  number of warnings and the time after which they are forgotten can be edited, common tricks are filled in
* Automatic ban: these disconnections can count, too

## 1.16.0 (2026-12-26)

* Roles are visible in the game: the server puts a tag in front of the name, for example `[Admin] Falco`. The tag of each role
  is chosen in Players, Roles, or switched off. Players without the role cannot use it in their names
* The history of a player is a full record of the visit: also what others wrote and did, every command including `!join`,
  `!password` (without the password) and `!help`, commands from the console of the game, answers and messages of the server, pauses
* Players, Chat and events replaces the search in the chat: all lines with a choice of time, player and kind, search in texts and names,
  what happened around a line, and a download as a text
* List of players: roles are aligned in one column on the right

## 1.15.2 (2026-12-26)

* Automatic ban: the disconnections that count are chosen by switches in a tidy list

## 1.15.1 (2026-12-26)

* Automatic ban: choose which disconnections count: rude words, flooding the chat, the name Player and long watching. The first
  two are chosen at first. The text for players names those that are on

## 1.15.0 (2026-12-26)

* New rule **Automatic ban**: who is disconnected for rude words or flooding several times is banned, and may come back by
  itself when the time is up. The number of disconnections, the time in which they count and the length of the ban can be
  chosen, the text of the rules for players tells about it. Bans are shown on the page Players and can be lifted there
* The page Players shows the warnings that count now, for example 1 / 2, in the list and on the card of the player, with the
  time when they are forgotten and a button to reset them. They are kept over a restart of the web interface
* Warnings about rude words and flooding tell the player how many there are (1/2) and when the next one disconnects
* The page Chat shows warnings, disconnections by rules and commands in words instead of `bad_words`, and the reason of leaving
* The page Chat always loads the history, also when something was written before it was opened
* A disconnection by a rule is always part of the history of the player

## 1.14.1 (2026-12-26)

* Rules about rude words and flooding forget their warnings after a chosen time without another one, one hour at first.
  Until now they counted until the web interface was restarted

## 1.14.0 (2026-12-26)

* The page **Players** is new: a list of everybody who has ever been on the server, with search by name, address, key and note,
  and a card of each player with visits, time on the server, names, addresses, other players from the same address and access
* History for incidents: connections with the reason of their end, chat, changes of names and companies, kicks, warnings and
  disconnections by the rules, commands. It can be filtered and downloaded as a text
* Search in the chat of all players. Bans of addresses also when the player is not here
* Roles that belong to the key of a player: server admin (console of the server without a password, commands in the chat),
  moderator (commands `!kick`, `!ban`, `!pause`, `!unpause`) and trusted player. Rules for players and chat leave them out
* Delete a line, a visit, a player, the whole chat or everything, and choose how long the history is kept (one year at first)

## 1.13.1 (2026-12-26)

* The rule about rude words comes with a list of common Czech, English, Polish and German ones, ready to be edited
* Accents no longer matter when words are compared

## 1.13.0 (2026-12-26)

* New page **Server rules**: ten ready sentences about good manners, own rules, and rules that the server keeps by itself.
  Everything is off at first, can be adjusted and has its own wording for players
* Abandoned companies: open them after some days without the owner, give them to the first player without a company, make
  room on a full server, delete them later, delete companies without vehicles, spare big or protected companies. The game
  is saved before every deletion
* Players: companies per player, starting bonus, a name of their own, time limit for spectators. Chat: rude words and flooding
* Messages know the value `{rules}`, the text made of all rules that are on. First visit, joining and the answer to a word
  in the chat take it over with one switch and can still be edited
* New automatic messages: company waits for a player, company has a new owner, abandoned company deleted
* Long texts in newspapers and windows are shown in small letters without the picture, so that they fit on the screen.
  What is still too long goes to the chat instead of failing

## 1.12.0 (2026-12-26)

* OpenTTDAdmin can be installed on a clean server without OpenTTD. The installer prepares the user, the directory, the
  start script and the systemd service of the game server
* **Updates** then offers **Install OpenTTD**: it asks for the name, password, size of the map and a few more things,
  downloads the official server, checks it, adds OpenGFX, writes the configuration, creates the map and starts it.
  If the server does not start, it is removed again
* The new service continues with the newest complete saved game after every restart
* The installer installs every missing tool and package by itself, also on a minimal system, and can be run again after
  it was interrupted
* The installer always sets up iptables. Where firewalld is running, it asks and replaces it, and keeps all ports of SSH open
* Installation on systems without IPv6 and on AlmaLinux 10
* Existing installations, their services and firewalls are not changed by the upgrade

## 1.11.1 (2026-12-26)

* Mods are installed with their default settings. Until now a mod installed on the web got zeros instead, so for
  example some sets of trains offered no trains. New maps are repaired by themselves; for a mod in the running game
  open its settings and use **Restore default values**
* Settings of a mod in the running game show the values that the game really uses
* Pictures are drawn with the default settings of the mod, and taken straight from the file if the mod does nothing
  alone or cannot be started. Mods without a picture are tried again
* Mods without any graphics say so in the catalogue

## 1.11.0 (2026-12-25)

* Page Updates: pictures of all mods in the catalogue can be drawn at once, with a progress bar: only missing ones and new versions,
  up to a chosen size of mods. It goes on after a restart of the service
* The same by a plan, every day or once a week
* Pictures of versions that are no longer in the catalogue are deleted

## 1.10.0 (2026-12-25)

* New look of the catalogue of mods: categories, countries, popular mods first, obsolete ones hidden, details of each mod
* Pictures of mods. The official catalogue has none, so they are drawn on the server from the mods themselves
* Installing a mod also switches it on, for new maps and, if chosen, in the running game (experimental)
* New page Installed: switch each mod on and off, for new maps and in the running game, change its settings, delete it.
  Settings of a mod that is switched off are remembered
* Updates of mods: a check, updating one or all of them with their settings kept, and a regular check
* Mods that the catalogue does not offer for the version of the server are marked
* An upgrade of OpenTTD first shows what the catalogue says about the used mods and the new version. Afterwards it checks
  that the game still has all of them, otherwise the old version comes back
* Fix: mods of servers with OpenTTD 15 were read with wrong IDs
* Fix: the editor of templates showed icons among big letters as empty boxes. The game always showed them well

## 1.9.0 (2026-12-25)

* New page Mods, a manager of mods (NewGRF): the list for new maps with its order and settings of each mod, files on
  the server, upload of own .grf, .tar and .zip files, and download from BaNaNaS, the official catalogue of OpenTTD,
  with everything a mod needs
* Every list of mods is tried in a separate copy of the game first, so a broken mod does not end the server
* Experimental: change mods of the running game. The game is saved, changed and tried in a separate copy, then loaded.
  If the server does not keep it running, the previous game comes back
* The map and the live game on the web work with mods. The map did not find mods of the server before

## 1.8.2 (2026-12-25)

* The message Game paused is sent just before a pause made on the web, so it can be a newspaper or a window too.
  A pause made in another way is announced in the chat at once, and pauses while players connect are left out
* Live game: a button for sending a message in a window over the game
* Fixed missing gaps between fields in forms

## 1.8.1 (2026-12-25)

* Page Status: Export data downloads one file with all measurements, settings, processes and logs for looking for
  the cause of a slow game. Passwords, keys and addresses are left out, the running game is added only when asked for
* Public keys of players were squeezed into one character per line
* The chart of vehicles shows zero, not missing data, while there is no company

## 1.8.0 (2026-12-25)

* New page Messages: newspapers, windows and chat for everyone, one company or one player, with a preview
* Templates of messages with a visual editor: fonts, colours and icons of the game, pictures and big lettering made
  of characters, values such as the name of the player. Nine templates to start with
* Automatic messages for 22 events of players, companies, the world, the clock and the server, each with its own
  text, template and conditions. All are off until they are switched on
* History of sent messages
* Newspapers with a look need the running game to be saved and loaded once, the page Messages offers it

## 1.7.0 (2026-12-25)

* New page Backups. One file locked with a password (AES-256) holds the data of OpenTTDAdmin, the configuration of
  the OpenTTD server, the running game, other saved games and add-ons
* Backups go to a folder of this server, SFTP, SCP, FTPS, FTP and Windows shares (SMB), by a schedule
  or by a click. Old backups are removed by their number and age
* Backups can be tried: the newest one is fetched and everything a restore needs is checked, without changing anything
* Restore on the page Backups or with `openttdadmin restore`, OpenTTDAdmin and the game server together or each alone.
  The current state is saved first and comes back when the restored game does not start
* An upgrade of the OpenTTD server makes a backup to every place first and goes on only when it has reached them all
* The message after saving some settings is translated

## 1.6.0 (2026-12-25)

* The OpenTTD server can be upgraded from the page Updates. The running game and the configuration are backed up
  first, then the new version goes on with the same game. If anything fails, the previous version comes back
* Regular checks for new versions of OpenTTDAdmin and of OpenTTD, every day or every week. They only
  look and show the number of new versions in the menu, nothing is installed by itself

## 1.5.0 (2026-12-25)

* New page Status: speed of the game, computing time per tick and what it is spent on, processor and memory
  of the game, the server, OpenTTDAdmin and MariaDB, system load, disks and network
* Charts for 1 hour, 24 hours, 7 days and 90 days, and a table with the average and the extremes. One
  point is stored every minute and kept for 90 days

## 1.4.2 (2026-12-25)

* A running update shows its progress clearly: finished steps are ticked, the current one is highlighted and
  turns, and the restart of the web interface is a step of its own

## 1.4.1 (2026-12-25)

* Game settings: the switch "Show expert settings" no longer slides over the list of groups when scrolling
* The setting for the number of companies says that OpenTTD allows no more than 15

## 1.4.0 (2026-12-25)

* The page Players shows the public key of every connected player, with buttons to show it in full and to copy it
* Players with access to a company: whole keys can be shown and copied, permanent access is marked apart
  from access that exists only while the company is open, and can be given permanently with one click
* The access dialog of a player ticks only permanent access. Companies open to everyone looked permanent there
* Single keys can be removed also while the company is open to everyone
* The table of companies marks companies that are open to everyone and shows who is playing in them now
* No empty colour frame next to spectators any more
* Passwords of the server and of companies have a copy button, the buttons are aligned

## 1.3.0 (2026-12-25)

* Companies can be opened to everyone and locked again with a switch in "Password and access". Locking
  takes back only the access that players got because the company was open
* Messages in the corner no longer catch clicks meant for the controls under them
* The documentation explains all ways to let players into a company

## 1.2.0 (2026-12-25)

Updates

* New page Updates: check for new versions on GitHub and install them from the web interface
* Releases are signed, online updates install only packages with valid signatures
* The address of the releases can be changed
* A failed upgrade restores the previous program, database and system files

Fixed

* The map could not be drawn ("EOF") on servers with several processors
* The live game was disconnected as too slow ("Your computer is too slow") after 15 seconds in a background browser tab, and it needs less power behind other pages
* The help for adding a player by key described a wrong place

License

* OpenTTDAdmin is now under the MIT License. The included parts of OpenTTD stay under the GPL, version 2

## 1.1.0 (2026-12-25)

Companies and players

* Edit companies: money, loan, loan limit, name, manager, colours, automatic renewal
* Vehicles of a company: rename, start, stop, send to depot, sell; one by one or all at once
* Company passwords, shown and changed on the web, used in the game chat with `!join` and `!password`
* Access per player: every stored key is listed and can be removed, companies of a player are ticked in a list
* Play as a company in the live game
* Rename players

World

* New page World: towns, industries, stations and signs with their operations, and newspapers to all players
* The map is drawn by OpenTTD with its real graphics, down to single vehicles
* Operations on the map: raise, lower, level, demolish, plant trees, found towns, build industries, place signs

Interface

* Menus on the right mouse button in tables and on the map
* The pause button reacts at once, is easy to see and available on every page
* Passwords are entered twice and can be shown with an eye, also those stored on the server
* Dark appearance by default
* Joining, leaving and moving players appear in the chat history

Fixed

* "World generation" and "New games" in the game settings could not be opened
* The time limit for entering the password was hidden like a password
* Landscape and town names of new games are offered as lists

## 1.0.0 (2026-12-25)

First release.

* Live OpenTTD 16.0 client in the browser
* Players, companies, chat, game settings, saved games, map, console, records, administrators
* English and Czech interface
* Interactive installer with nginx, MariaDB, self-signed certificate and iptables; unattended upgrade
