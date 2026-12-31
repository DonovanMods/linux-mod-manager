---
title: Updating, rolling back and locking
nav_order: 6
---

# Updating, rolling back and locking

## Checking for updates

On the main screen, an **Updates** card appears whenever a mod has a newer
version. From there you can:

- click **Update all** to take every update, or
- tick just the mods you want and update those.

Each mod in the library also gets an **Update** button when it has one
waiting. **Check for updates** in the library toolbar asks the mod sites
again right away.

The library's **Updated** column shows when lmm last changed each mod's
installed version, whether by an update, a rollback or an update from a
file. On a wide enough window (1440 pixels or more) an **Installed** column
beside it shows when the mod was added to the profile. A mod that has never
been updated shows its install date in both. Choose **Sort → Recently updated**
to put the most recently updated mods first.

Checking asks each mod's site in turn, so on a big profile it can take a
few seconds. The rest of the page doesn't wait for it. While the check
runs, a line above the cards says what it is doing and how far it has got,
for example "Checking 42 mods for updates (17/42)…". The Updates card
appears when the check finishes. The verify behind the **Health** card
shows the same kind of line ("Verifying 42 mods…"). After checking the mods
against their sites, the verify checks the files it deployed, and the line
names each step and its count, for example "Checking deployed files
(1,200/23,236)…". In the terminal, `lmm verify -v` prints a line as each of
those steps starts. Switching game or profile shows these lines too, under
the new profile's own library.

### Mods that haven't changed

lmm remembers what it found the last time it checked each mod. When the
mod's site can say which mods changed since then, lmm asks it once for the
whole game and checks only those mods again. NexusMods can say this. The
rest are answered from the last check: still up to date, or the same update
still waiting. A big profile's check is then a few requests instead of
hundreds.

The check says how many it answered that way, for example "340 mods
unchanged since the last check, not asked again". **Check for updates**,
and `lmm update --refresh`, ask about every mod.

The same goes for each mod's list of files. A deploy, a profile switch or
apply, or an install uses the list lmm already has for a mod that hasn't
changed, instead of downloading it again. If that list lacks a file lmm
needs, lmm fetches it again before going on. **Re-verify** and
`lmm verify --refresh` ask for every list again.

In the terminal:

```bash
lmm update
lmm update <mod-id>
```

`lmm update` on its own lists the mods that have updates. Give it a mod's id
to update that mod. `lmm list` shows each mod's id.

In Icarus, lmm merges your mods into one pak. When the game patches its
own pak, or you change which mods are on, the Updates card lists that
merged pak (**Icarus Merged Pak**) and `lmm update` marks it
`[recompile]`. Updating it rebuilds the pak from the mod files lmm already
has, without asking any mod site, so it works even for a mod the site no
longer lists. The Health card's **Repair** for the same pak does the same
rebuild. If a mod's files are missing from lmm's cache, the rebuild stops
and names that mod: run `lmm verify --fix` to download it again, or
reinstall it from a downloaded file with `lmm update <mod-id> --from-file`.

### A mod that left its site

Sometimes a mod disappears from its site, or its author publishes it again
under a new id. lmm can no longer check it for updates, so the Updates card
names it as "no longer in its source's catalog", and the Health card says
the same. lmm then looks on the same site for a mod with the same name and
the same author. If it finds exactly one, both cards offer a **Re-link
to** button naming the new id. That button opens the usual re-link preview with the new id
already filled in, and nothing changes until you press **Re-link**. If it
finds several, it lists them all and leaves the choice to you: open the
mod's page and use **Re-link…**. A re-link keeps the files lmm already
downloaded, so nothing has to be downloaded again.

In the terminal, `lmm update` and `lmm verify` print the matching command,
for example:

```text
moved?   looks like 8m1z04vNo2CCdKcD2C0H (same name and author): lmm mod edit dLs3nvmWj5uOPnXxezGe -s icarus --to-source-id 8m1z04vNo2CCdKcD2C0H
removed: lmm uninstall dLs3nvmWj5uOPnXxezGe -s icarus
```

If the mod was removed for good, uninstall it.

Icarus is different. Its catalog gives a mod a new id whenever the mod is
removed and added again, which happens routinely, so lmm does not wait
for you there. When it finds exactly one match, with exactly the same
name and author (only case and spacing may differ) and a version that is
not older than yours, lmm re-links the mod itself the next time it checks for
updates: when you run `lmm update`, or when the web UI checks. The
Updates card and the Health card say so, and the activity tray shows the
re-link as an automatic job:

```text
Bear Mount moved to a new ID in Icarus (Project Daedalus); re-linked (dLs3nvmWj5uOPnXxezGe -> 8m1z04vNo2CCdKcD2C0H)
```

In the browser the line stays on the Updates card until you click its
**Dismiss** button or click **Check for updates**. The terminal keeps no
such line: `lmm update` prints it only on the run that re-linked the mod,
so there is nothing to dismiss there.

The mod keeps its files and its version. If the new id has a newer
version, it shows up as an ordinary update. lmm leaves a locked mod
alone, and it waits while another job is running or the game is running.
Anything less certain - two matches, even if one of them is an older
copy, a name that matches only once punctuation is ignored, or a match
whose version is missing - gets the **Re-link to** button instead.
`lmm update --dry-run` only prints the suggestion. If lmm finds several
matches, it still leaves the choice to you.

### Files you changed

A config file you edited in the game folder stays as you left it when the
mod updates; the update's preview and result name it. See
[Files you edited](troubleshooting.md#files-you-edited).

## Updating lmm itself

Once a day, lmm asks GitHub whether a newer version of lmm is out. The first
time it does, it tells you so in the terminal: after the command you ran, or
in the window running `lmm serve`. When there is one:

- the browser shows a notice across the top of the page with a link to the
  release notes. Close it with its **✕** button: that hides the notice for
  that version only, and it comes back when an even newer version appears.
- the terminal prints a one-line notice after a command, with the command
  that upgrades lmm when your package manager installed it.

To check yourself, and see how lmm was installed:

```bash
lmm version
lmm version --check
```

`--check` asks GitHub right now instead of using the answer from earlier
today. To turn the daily check off, add this line to `~/.config/lmm/config.yaml`:

```yaml
update_check: false
```

`lmm version --check` still works when the daily check is off.

### Let lmm update itself

If you installed lmm from the `.tar.gz` download, or built it yourself, lmm
can install the new version for you:

```bash
lmm self-update
```

It tells you which version it found and asks before it changes anything.
Add `--yes` to skip the question, or use `--check` to only see whether
there's a new version. Before it installs anything, lmm checks that the
download really is an lmm release: it must carry the lmm release
signature, and the file must match its published checksum. If either check
fails, lmm stops and leaves your copy alone.

`lmm self-update` replaces the `lmm` program and stops there: it never
restarts the background web interface (see
[Run the web UI in the background](background.md)), because it can't see
what's running in the browser. With automatic updates on (the default), the
background web interface notices the new version within a minute and
restarts itself onto it once nothing is running in it. Otherwise, or if you
started `lmm serve` yourself in a terminal, it keeps running the old
version, and the browser shows a notice asking you to restart it: run
`lmm service restart`, or for one you started yourself, stop
it with **Ctrl+C** and run `lmm serve` again.

Only one update runs at a time. If you start `lmm self-update` while
another is already running (the automatic one, for example), it says so and
stops; run it again once the first has finished.

`lmm self-update` doesn't work in these cases, and tells you what to do
instead:

- **Your package manager installed lmm** (a `.deb`, `.rpm` or `.apk`
  package, or the AUR). Update it the way you update other programs; lmm
  prints the command.
- **lmm is in a folder you can't write to**, such as `/usr/local/bin`. lmm
  never asks for your password or uses `sudo`. Move `lmm` into a folder of
  your own, such as `~/.local/bin`, and run `lmm self-update` from there.
- **lmm can't tell whether your package manager installed it.** This
  happens when the package manager is busy, for example while another
  update is running. lmm leaves your copy alone; try again in a minute.

### Update lmm automatically

If you installed lmm from the `.tar.gz` download, or built it yourself, lmm
updates itself. You don't need to set anything up. When the daily check
finds a new version, lmm installs it by itself, with the same checks as
`lmm self-update`: the download must carry the lmm release signature and
match its published checksum, or nothing changes.

- **In the terminal**, lmm starts the update in the background after the
  command you ran, and says so. Your command isn't slowed down, and closing
  the terminal doesn't stop the update. A script never starts one.
- **In the browser**, the background web interface installs the update
  itself.

Whichever of them installed it - the terminal, the browser, or the daily
timer - only replaces the `lmm` program. The background web interface
notices the new version within a minute and restarts itself onto it. If you
started `lmm serve` yourself in a terminal, it asks you to restart it
instead.

An update never starts while lmm is busy with something else, such as a
deploy or an install in the terminal or the browser; it waits and tries
again later. The background web interface restarts only when nothing is
running in it, and starts no new work while it restarts. If something is
still running after ten minutes, it doesn't restart at all, and the browser
asks you to restart it when you're ready.

The first time lmm updates itself, it tells you once, in whichever you use
next, the terminal or the browser:

> lmm updated itself to v2.4.0. To turn this off: auto_update: false in
> config.yaml, or Setup > Updates.

Later updates get a one-line notice. Only one update runs at a time. If an
update fails, lmm waits a day before it tries that version again. If lmm
can't reach GitHub to find out about new versions, it waits an hour before
asking again, then two, and so on up to a day. The terminal's background
update writes what happened to `~/.local/share/lmm/auto-update.log`.

To turn automatic updates off, add this line to `~/.config/lmm/config.yaml`:

```yaml
auto_update: false
```

Or, in the browser, open **Setup** (the ⚙ in the top bar), choose
**Updates**, and turn off **Update automatically**. That page also shows
the version you have, the newest release, how lmm was installed, and the
last automatic update. lmm still tells you about new versions while
automatic updates are off; you install them with `lmm self-update`.

lmm never updates itself when your package manager installed it, or when
it's a development build. Setup > Updates says so, and the switch is off.
It also can't update itself from a folder you can't write to, such as
`/usr/local/bin` (see above). If you turned off the daily check
(`update_check: false`), lmm never hears about a new version, so it doesn't
update itself either.

{: .note }
lmm 2.2.0 had automatic updates off unless you turned them on. If you have
2.2.0, run `lmm self-update` once by hand to get the version that turns
them on.

#### A daily timer, for computers where you rarely use lmm

lmm only learns about a new version when you use it. On a computer where
you rarely do, set up a daily timer (this also sets up the background web
interface):

```bash
lmm service install --auto-update
```

The timer runs once a day at a random time in the first hour after
midnight, or the next time you log in if your computer was off. It obeys
`auto_update: false` too. If its update fails, for example because your
network isn't up yet, it tries again five minutes later, up to three more
times. `lmm service uninstall` removes the timer along with the background
web interface.

## Going back to an older version

If an update breaks something, roll it back. In the browser, open the mod
(click **More info →** in its side panel) and use the **Versions** table to
install any earlier version. In the terminal:

```bash
lmm update rollback <mod-id>
```

lmm keeps the installed version of each mod and the 3 newest versions
before it, plus any version a profile, a lock or a snapshot still needs.
Older ones are removed after an update. See
[Disk space and the mod cache](cache.md) to keep more, or fewer.

## Reinstalling a mod, or starting it over

When a mod misbehaves, putting its files back is often enough. In the
browser, choose **Reinstall…** from the mod's row menu or its side panel.
In the terminal:

```bash
lmm mod reinstall <mod-id>
```

A reinstall puts the installed version's files from the cache back in the
game folder, downloading only what the cache is missing. Nothing else
changes.

### Reset installation

**Resetting a mod's installation** goes further: the mod starts as if it
had never been installed. This is what mod authors call a "fresh
install". Choose **Reset installation…** from the row menu or the side
panel, or run:

```bash
lmm mod reinstall <mod-id> --reset --dry-run
lmm mod reinstall <mod-id> --reset
```

Resetting the installation:

- removes every file the installed version deployed;
- sets aside the files the mod made while the game ran, such as its
  settings, logs and caches: lmm moves them to its set-aside folder and
  never deletes them;
- puts the mod's own copy back over any of its files you changed, and
  sets your changed copy aside too (an ordinary reinstall, deploy or
  update keeps your changes). The files come from a copy lmm can prove
  is the mod's own: its cache, when every file matches the checksum lmm
  recorded when it deployed it. Otherwise the reset downloads the
  mod again, as a first install does. That is always the case with the
  symlink method (the default), where an edit through the link changes
  lmm's copy and no checksum is kept. Any file you changed that way is
  set aside too, as a copy. lmm finds such an edit only when it compares
  the download, so the plan cannot count it yet and says it is kept
  instead. The plan says where the files come from ("Files from: a new
  download" or "Files from: lmm's cache"). If the mod can't be downloaded
  again (it was imported from an archive on disk, your account can't
  download through the source's API, its source only serves it by hand,
  or the source is gone or not answering), the reset goes on from
  the cache and says plainly that files you edited may come back as
  edited, naming them when lmm knows which. When a download it planned is
  refused at the time, the activity tray reads "Installing from lmm's
  cache" with that sentence, never a failed download;
- asks the mod's FOMOD installer its questions again, as on a first
  install. A mod that a collection installed replays the answers the
  collection installed it with instead (an update that resets the
  installation keeps the answers recorded for the mod);
- installs the version again. The mod keeps its place in the load order,
  its lock, its update setting and the profile's overrides.

To reset the installation while taking an update, tick **Reset
installation** in the update confirmation for a single mod, or run
`lmm update <mod-id> --reset`. The new version then starts clean.

**lmm never touches save games.** If a mod's author says to start a new
save after an update, do that yourself.

#### Which files are set aside

lmm sets a file aside only when it can tell the file belongs to the mod.
Files a mod creates in its own folders are found. Files it writes into
the game's folders are found only where lmm knows the mod's naming
convention.

- **The mod's own folders.** A folder lmm created when it first deployed
  this mod, and that no other mod has ever deployed into, in any profile:
  anything that appeared there since is the mod's, and a new folder made
  inside it goes whole. Once another mod deploys into the folder, it stays
  shared even after that mod is gone, because that mod may have left its
  own files there. Two things are never counted, even there. A folder
  where the game's mods install (Cyberpunk 2077's `archive/pc/mod` or
  `r6/scripts`, a script extender's plugin folder, `BepInEx/plugins`) is
  shared by nature, even when lmm created it for the first mod. And mod
  content isn't something a mod made: a file of the same kind as one lmm
  deployed into that folder (an `.archive` you dropped in beside the
  mod's, a `.dll` beside its `.dll`), or a new folder holding one, stays.
  Settings, logs and caches (`.ini`, `.json`, `.log`, `.cfg`, `.toml` and
  the like) are still found.
- **The game's folders.** A folder that was there before lmm deployed
  into it, or that other mods share: only a file whose name the game's
  adapter recognises is the mod's - a script extender plugin's `.ini`,
  `.toml`, `.json` or `.log`, an MCM settings file, or a BepInEx plugin's
  `<GUID>.cfg`, where the GUID is the one the plugin's own DLL declares.
  BepInEx's own `BepInEx.cfg` is never touched.

Everything else stays where it is, including the game's own files, files
that were already in a folder before lmm first deployed there, and
anything in a folder another game entry deploying to the same place
uses. The
plan lists every file it will set aside, and why. lmm only began recording
what a folder held before its first deploy in this release, so for a mod
deployed earlier the plan says once: "lmm started tracking files this mod
creates on <date>; files it created before then cannot be identified".
Those older files stay in place.

#### Getting set-aside files back

The result names the folder the files went to, under
`~/.local/share/lmm/set-aside/<game>/`, where each reset gets a
folder of its own with a `manifest.json` that lists every file and where
it came from. To put the files back, open the mod's page and choose
**Restore set-aside files…**, or run:

```bash
lmm mod restore-set-aside <mod-id> --dry-run
lmm mod restore-set-aside <mod-id>
```

A file you edited also goes there when lmm deletes the cached copy it was
in: when you uninstall the mod, or lmm removes an old version from the
cache.

Restore puts back the newest set-aside of the mod; run it again for an
older one. It never overwrites anything. If the mod has made a new file
at one of the original places, restore lists it and puts nothing back
until you move or delete that file. That includes a file you changed:
the reset put the mod's own copy there, so delete it first if
you want yours back. The mod doesn't have to be installed any more: its
search result offers **Restore set-aside files…** too.

If a reset fails before the new version is in place, lmm puts
every set-aside file back itself, including a file you changed: your copy
goes back over the mod's own copy, but only where that is still the
file lmm deployed. If it fails after, the files stay set
aside and the error names the folder and the restore command.

`lmm mod restore` is a different command: it puts back a mod's own
deployed files after something else replaced them (see
[Troubleshooting](troubleshooting.md)).

## Choosing how each mod updates

Each mod has an update setting:

| Setting             | What it means                                              |
| ------------------- | ---------------------------------------------------------- |
| **Notify** (normal) | lmm tells you about updates, and you decide                |
| **Auto**            | lmm installs updates for this mod when it checks           |
| **Pinned**          | lmm stops checking this mod for updates at all             |

Change it in the mod's side panel, or in the terminal:

```bash
lmm mod set-update <mod-id> --auto
lmm mod set-update <mod-id> --notify
lmm mod set-update <mod-id> --pin
```

### When Auto mods update

lmm checks for updates when the main screen loads in the browser, when you
click **Check for updates**, and when you run `lmm update`. Each of those
checks installs the updates of your **Auto** mods straight away. Nothing
checks in the background, so with the browser closed and no `lmm update`
run, Auto mods wait for the next check.

In the browser, the update runs like any other job. The **Updates** card says
"Applying 1 automatic update…" while it works, and the activity tray lists it
as "Updating automatically", with what it applied. When it is done, those mods
leave the card. A few things hold it back:

- **The game is running.** lmm waits until the game closes, so it never
  replaces files the game is using. The card then says, for example,
  "1 automatic update waiting for World of Warcraft to close". The first
  check after the game closes installs it. lmm knows a game is running when
  a program from the game's folder is running, whether you started it with
  **Play**, `lmm launch` or anything else (Steam, Proton and Wine games
  included, and a game folder that is a symlink to another drive). A launcher left open after the game closes, such as Battle.net
  or Steam, doesn't count. When lmm can't tell, it installs the update.
- **Something else is running.** If a deploy, install or other job is under
  way, lmm leaves the update for the next check rather than queueing it.
- **The update failed.** lmm doesn't keep retrying a failed update. It stays
  on the card for you to update by hand, with a line saying why, for example
  "Automatic update failed for EllesmereUI 9.7.1 - the download timed out.
  Check for updates to retry.", and **Show the job** opens its result in the
  activity tray. The activity bell counts it until you open the tray. lmm
  tries it again when a newer version comes out, or when you click **Check
  for updates**.
- **Locked, manual-download or Steam Workshop mods** are never updated
  automatically, whatever their setting. A manual-download mod whose author
  allows downloads through apps again is updated automatically once more
  (see [When the author turns downloads back on](manual-mods.md#when-the-author-turns-downloads-back-on)).
- **Only the active profile** is updated: the one whose mods are in the game
  folder. Looking at another profile's updates never installs them.

`lmm update` in a terminal installs Auto mods' updates as it always has, with
or without the game running.

## Skipping updates

Not ready for a particular update? Skip it. lmm stops mentioning that version
and tells you again when a newer one comes out. Skipping isn't pinning: the
mod is still checked.

On the Updates card, each mod has a **Skip** button, and **Skip all** skips
every update the card lists, even when the card also says a site couldn't
be checked. Skipped updates move to a quiet "N skipped
updates" line under the cards. Open it to **Unskip** one, or **Unskip all**.

In the terminal:

```bash
lmm mod skip-update <mod-id>
lmm mod unskip-update <mod-id>
lmm update --skip-all
lmm update --unskip-all
```

`--skip-all` skips every update `lmm update` would list right now, and
`--unskip-all` offers every skipped update again.

A mod another program keeps up to date isn't checked at all: lmm leaves
its updates to that program. `lmm update` counts it under "managed by
another program". See
[Mods another program keeps up to date](manual-mods.md#mods-another-program-keeps-up-to-date).

## Locking a mod to one version

**Pinned** only stops lmm *asking* about updates. A **lock** goes further:
it says "this profile uses exactly this version". lmm then refuses to update
the mod, and returns it to that version whenever the profile is deployed or
applied, until you unlock it.

Lock a mod when a newer version would break your setup, or when you share a
profile and everyone needs the same version.

In the browser, use the lock in the mod's side panel, or **Lock** in the
mod's **⋯** menu. In the terminal:

```bash
lmm mod lock <mod-id>
lmm mod lock <mod-id> 1.2.3
lmm mod unlock <mod-id>
```

With no version, the lock holds the version you have now. Locking to a
different version changes the record straight away; the game folder catches
up the next time you deploy or apply the profile.

### Mods locked by a collection

A collection decides which version of each of its mods you have, so
importing one locks every mod it pins. lmm doesn't check those mods for
updates at all. The collection updates them, all at once, when its curator
publishes a new revision. Checking is quicker for it, too: a big collection
can have hundreds of mods.

Instead of a row per mod, the Updates card says how many mods the
collection locks, for example "352 mods locked by collection Welcome to
Night City (not checked)", with an **Update collection…** button. `lmm
update` prints the same line with the command to run:

```bash
lmm profile sync <profile> --collection
```

Instead, lmm checks the collection itself. For a NexusMods collection, it
asks NexusMods for the collection's latest revision, one quick request,
and the line says either "Collection Welcome to Night City: revision 31
available (installed 30)" or "up to date (revision 30)". A newer revision
brings the Updates card up even when no mod has an update. **Update
collection…** fetches that revision and shows what would change before
anything does.

lmm remembers the answer for five minutes, so opening pages doesn't ask
again. **Check for updates** (or `lmm update --refresh`) asks right away,
and updating the collection forgets the old answer. If NexusMods is
holding requests after too many, the line says until when, for example
"NexusMods is holding requests until 14:03; revision not checked".

A collection you made yourself, by exporting your own profile, isn't
checked: you're its author, so there's no newer revision to fetch.

A collection **imported from an address** (an `.lmmc` link) is checked
too. When you import it, lmm notes the tags the address's server sent
with it (its ETag and Last-Modified). The check sends them back, and a
server that sees nothing changed answers "not modified" without sending
the collection again, so it costs almost nothing. If the collection did
change, lmm reads its version and says whether it's newer than yours. A
server that sends no such tags, or a collection imported before lmm kept
them, is downloaded in full to check, at most once in five minutes.
Updating the collection notes the new version's tags.

The check waits at most 20 seconds for the address, so a slow server
never holds up the update check, and a failed answer is remembered for
the same five minutes. A collection that carries no version is reported
as checked with its version unknown, and one older than yours as an
error, since updating to it would be refused.

Some collections can't be checked:

- **Imported from a file**: there's nowhere to ask. Import the new
  version of the file with `lmm profile import <file> --force`.
- **A Steam Workshop collection**: Steam keeps those items up to date
  itself, so there is no collection revision to check.

To manage one of those mods yourself, unlock it. It is then yours: the
collection no longer changes its version, and lmm checks it for updates
like any other mod. The mod's side panel and its **⋯** menu say so before
you unlock it, and `lmm mod unlock` says so afterwards. A mod you lock
yourself is still checked: its update is listed with a 🔒, because you may
want to know about it.

{: .note }
A lock needs a mod site that can find old versions of a mod: NexusMods,
CurseForge, Thunderstore and similar. For a mod lmm can't look up, such as
one you added from your own download, use **Pinned** instead.
