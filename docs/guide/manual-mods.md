---
title: Mods you downloaded yourself
nav_order: 7
---

# Mods you downloaded yourself

Sometimes lmm can't download a mod for you:

- the mod's author has turned off downloads through apps,
- your NexusMods account isn't Premium (for a whole collection at once, see
  [below](#a-nexusmods-collection-on-a-free-account)), or
- the mod isn't on any site lmm connects to.

In every case you download the file in your web browser yourself, and then
give it to lmm. lmm still installs it, keeps track of its files, and can take
it out again later.

## When an install or update fails

If lmm can't download a mod you asked for, it tells you, with a link to the
mod's page. In the browser, an **Install from file…** button (or **Update
from file…** for an update) appears right next to that link:

1. Click the link and download the file from the mod's page.
2. Click **Install from file…** and choose the file you downloaded.

If the reason is a free NexusMods account, the message says your account
isn't Premium. Nothing about the mod itself is wrong, so lmm keeps trying
to download its updates, and they work as soon as the account (or the API
key) is Premium.

lmm already knows which mod it is, so it can still tell you about updates
for it later. In the terminal, the error message prints the full command to
run, with everything filled in except the file. It looks like this:

```bash
lmm install --id 12345 -s curseforge --file 67890 --from-file ~/Downloads/SomeMod-2.0.zip
lmm update 12345 --from-file ~/Downloads/SomeMod-2.1.zip
```

### Several files with the same name

Some mods give every release the same file name: TradeSkillMaster calls
each one `TradeSkillMaster.zip`. lmm then tells the releases apart by
what's in the file: its exact size, and the checksum the site lists for
each file (CurseForge lists one; NexusMods lists only sizes).

- If exactly one of the site's files matches, lmm knows which release you
  have and doesn't ask for its version.
- If that's a different release from the one lmm expected (an older one,
  or a Classic build with the same name), the plan says which one, by
  version. You confirm it with **Install anyway** (or **Update anyway**,
  `--accept-mismatch` in the terminal). The same goes when lmm can tell
  it isn't the release it expected but not which of the others it is.
- If the site lists nothing that tells them apart (no checksums, and two
  files of the same size), and the one lmm expected may be among them,
  lmm says it couldn't tell which one this is and asks for the version.
  It records no file ID, so later update checks compare version numbers.
- If none of them matches, the plan says the file is a different build.

## A NexusMods collection on a free account

A free NexusMods account can [import a collection](profiles.md#importing-a-nexusmods-collection),
but NexusMods only serves downloads to Premium accounts, so the import
saves the profile with every mod **pending**. Download each mod's file from
the page the import linked, then hand lmm the whole folder at once:

```bash
lmm profile fill "Essential Mods" --game skyrim-se
```

With no folder named, lmm looks in your downloads folder (usually
`~/Downloads`); name another folder, or the files themselves, after the
profile.

lmm recognises each file by its size and checksum, which the collection
records for every file, so the names don't matter (a file your browser
renamed `SkyUI (1).7z` is still recognised). Each match is installed as if
lmm had downloaded it: with the installer choices and the mod type the
collection records, locked when the curator pinned it exactly, and set to
update automatically when the curator asked for the newest file. The plan
lists what will be installed, what is still pending, and why it didn't use
a file that was the size of a pending one; the folder's other files are
only counted, never listed; `--dry-run` shows it without installing anything, and
`-y` skips the question. Run it again as you download more: each run
installs what it finds.

lmm reads only the top level of the folder, never follows a link (a link
you name on the command line is refused too, unless it's the folder
itself), and only reads a file whose size is one of the pending files'
sizes, so pointing it at a big Downloads folder is quick. Your files are
copied, never moved or deleted. You can also name the files themselves
instead of a folder: `lmm profile fill "Essential Mods"
~/Downloads/skse64_2_02_06.7z`.

In the browser, use the import's entry in the activity tray (the bell), or
open **Manage profiles** and click **Fill from downloads…** on the profile.
Then either:

- click **Choose a folder…**, which opens at your downloads folder (a link
  to another disk is fine), and pick the folder the files are in. lmm reads the folder exactly as the
  terminal command does, and nothing is uploaded, so there's no limit on
  size or number; or
- drop the files there (or click **Choose files…**). Only files of a
  pending file's size are uploaded, up to four at a time, and none over
  2 GiB (choose the folder for those); the plan says how many more to drop
  once those are installed.

lmm needs the collection's recipe, which the import kept in its cache. If
it's gone, lmm downloads it again (a free account may), and if it can't,
the plan says so and matches nothing. A profile that didn't come from a
NexusMods collection has no checksums to match against: install its mods one
at a time from their files, as described above.

Use `lmm profile fill` rather than [adopting](#mods-already-in-the-game-folder)
a collection's files with `lmm import`: adoption takes files over where
they are and records no mod type, because lmm won't move files it has no
copy of in its cache, while a fill installs each mod with the type the
collection gives it (a script extender into the game folder, for example).

## When the author turns downloads back on

Once a mod's site refuses to let lmm download it, lmm marks the mod
**Manual** and stops trying: update checks still tell you about new
versions, but **Update all** and automatic updates leave it out.

Mod authors can change their minds. On CurseForge, an author can turn
downloads through apps back on. lmm notices this the next time it checks
for updates, from the terminal or in the browser, at no extra cost: the
check already asks the site about every mod. It takes the **Manual** mark
off, and says so once:

```text
SomeMod: automatic downloads are available again - CurseForge serves it through its API now
```

In the browser the same line appears on the **Updates** card until you
click its **Dismiss** button, or until you next click **Check for
updates**. If the line is the only thing on the card, the card offers no
update buttons, and once you dismiss the line the card goes away. A
dismissed line stays gone when the page reloads. The terminal has nothing
to dismiss: `lmm update` prints the line only on the check that found the
change, and keeps no record of it afterwards. From then on the mod is updated like any
other, including automatically if its update setting is **Auto**. If the
site refuses a download again later, lmm marks the mod **Manual** again.

lmm only removes the mark when the site says plainly that it allows the
download. A site that says nothing either way leaves the mark in place.

## A mod that isn't on any site

To add an archive (a `.zip`, `.7z` or `.rar` file) lmm has no record of, use
**Add mods ▾ → Import an archive…** in the library, or **⚙ Setup → Archive
import**. In the terminal:

```bash
lmm import ~/Downloads/CoolMod-1.0.zip
```

lmm names the mod after the file. It's installed and managed like any other
mod, but since lmm doesn't know where it came from, it can't check it for
updates.

{: .tip }
If you later find the mod on NexusMods or CurseForge, you can tell lmm where
it came from with **Re-link…** in the mod's **⋯** menu (`lmm mod edit` in the
terminal). After that, lmm checks it for updates like any other mod.

## Mods already in the game folder

If you copied mods into the game by hand before using lmm, lmm can find them
and take them over. Use **Add mods ▾ → Adopt untracked mods…** or **⚙ Setup
→ Adopt**. In the terminal:

```bash
lmm import
```

lmm looks up each mod on your connected sites by name. It only matches a mod
when it's confident, so a mod with a similar name is never mistaken for
yours. A name that shares only its first or last word with a site's mod
isn't a match: `LoreForever` is never taken for `ExploreForever`. Whatever
it can't match is still adopted and managed, just without update checks.

lmm never offers a folder it already tracks: one it deployed any file into,
in any profile of the game, one a mod another program manages lives in, or
one that holds links into lmm's cache. A mod that ships several folders
(EllesmereUI's `EllesmereUIBags`, `EllesmereUIChat` and the rest) is tracked
under every one of them. The preview lists those folders under **Already
tracked**, with the mod each belongs to.

By default every untracked entry is adopted. To adopt only some, untick the
others in the preview (**Select none**, then tick the ones you want), or name
them in the terminal; anything you don't name is left alone:

```bash
lmm import --only Questie --only Auctionator
```

An entry you name is always adopted, or lmm says why not: a name it can't
find, or an entry it already tracks (with the mod it belongs to), stops the
adopt before anything changes, and an entry that duplicates a mod you
already have is marked in the preview and reported as skipped when the
adopt finishes.

Two entries can turn out to be the same mod: a mod's main folder and a
companion folder that the source match ties to the same page, say. If you
pick both, lmm adopts the mod once. The preview marks the second entry
"same mod as" the first, and the finished adopt reports it as skipped.

Looking for links into lmm's cache means reading every file under each
folder, so on a very large mod directory the scan stops looking after
200,000 files. If that happens, the preview (and `lmm import`) lists the
entries it could not finish checking. They are still offered, but they may
be lmm's own, so check them before you adopt them.

## Mods another program keeps up to date

Some mods come with their own updater: an addon's companion app, a launcher,
a tool that updates itself. If lmm managed such a mod too, the two would
fight over its files. Tell lmm the other program manages it instead: in the
mod's **⋯** menu, choose **Managed by another program…** and, if you like,
type the program's name. In the terminal:

```bash
lmm mod set-managed 26886 --by "TradeSkillMaster app"
```

lmm keeps the mod in your library, marked **Managed**, and leaves its files
alone:

- deploying, switching or applying a profile, and purging never write,
  remove or replace them;
- uninstalling it only stops lmm tracking it (**Stop tracking**);
- update checks skip it, because the other program updates it;
- verifying checks only that its files are there;
- conflict checks still know which files it has, so another mod that
  overwrites one of them is still reported;
- its line in the game's plugin or load-order list (`Plugins.txt`,
  Cyberpunk 2077's `modlist.txt`, Baldur's Gate 3's `modsettings.lsx`)
  stays where it is, even when you purge.

The setting is for the whole game, not one profile: every profile uses the
same game folder, so the mod is managed by the other program in all of
them. Switching or applying a profile never installs, enables or removes
it, and a profile you create, duplicate or import later that lists it
treats it the same way. Installing it, or importing an archive of it,
is refused until you turn the setting off.

lmm can't enable, disable, update or re-link it while another program
manages it. To manage it with lmm again, choose **Manage with lmm again** in
the same menu, or:

```bash
lmm mod set-managed 26886 --unset
```

That also applies to every profile. Nothing on disk changes when you do
it. If the other program replaced a file lmm had deployed, lmm keeps that
file as yours and never overwrites it. lmm tells you how many such files
there are and offers **Restore lmm's files…** (in the terminal, the
`lmm mod restore` command it names), which puts lmm's copies back once you
confirm its preview. The mod's line in the game's plugin or load-order list
is lmm's again straight away, so disabling or purging the mod later takes
the line out with its file.

### Adopting a mod another program manages

A mod you haven't adopted yet can be adopted this way straight away. In the
adopt preview, tick **Managed by another program** beside it; that also
ticks it to be adopted. To adopt only that mod, choose **Select none**
first. In the terminal, name the scanned entry (the folder or file as it
sits in the game's mod folder) and the program:

```bash
lmm import --game wow --managed TradeSkillMaster --managed-by "TradeSkillMaster app"
```

That adopts only `TradeSkillMaster`, as managed by the app, and leaves every
other untracked entry alone. To adopt others in the same run, name them with
`--only` too. If lmm already tracks the mod (you installed it with lmm),
don't adopt it: hand it over with **Managed by another program…** or
`lmm mod set-managed`, as above.

As with the menu, that applies to every profile that has the mod. And when
you adopt in another profile a mod that another program already manages in
this game (another copy of it, matched to the same mod), lmm adopts it as
managed by that program and says so. The files such a mod already has in
the game folder count as tracked, so they aren't offered again.

A Steam Workshop item can't be handed to another program, because Steam
already manages it (see below).

## Steam Workshop items

Mods you subscribe to on the Steam Workshop are installed by Steam, and Steam
keeps them up to date. lmm can **track** them, so they show up in your
library and lmm tells you when they've changed. Use **Add mods ▾ → Track
Steam Workshop items…**, or:

```bash
lmm import --workshop
```

lmm never moves or deletes the files Steam manages. To remove a Workshop mod,
unsubscribe in Steam.
