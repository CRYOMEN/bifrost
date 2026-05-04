# Git Workflow

This is a solo-maintainer fork of [maximhq/bifrost](https://github.com/maximhq/bifrost). We track upstream, layer our own features on top, and never push back to upstream. This document is the playbook — read it before doing anything in git.

> **For Claude Code sessions:** the entire workflow lives here. If something below is unclear or contradicts what the user is asking for, ask before acting. Do not improvise on git topology, tag formats, or push targets.

---

## Why this topology

The fork at `CRYOMEN/bifrost` (`origin`) is **a full backup, not just a publishing point.** Together with the local working clone and the original `upstream`, we have triple redundancy:

| Copy            | What it holds                                                       |
|-----------------|---------------------------------------------------------------------|
| Local clone     | Full history + reflog (~30 days of "undo" for anything you push)   |
| `origin` (fork) | Mirror of every branch and tag we push — including upstream's tags |
| `upstream`      | Public source-of-truth for upstream commits and tags                |

Any one copy lost can be reconstructed from the other two. This is why:
- We **don't** need GitHub-side branch protection rules.
- We **keep** upstream's tags inside our fork (they're part of the backup).
- We can be relaxed about local force-pushes — reflog covers honest mistakes.

Treat this as the security model when reading the rest of this document.

---

## Repo layout

### Remotes

| Remote     | URL                                          | Push       |
|------------|----------------------------------------------|------------|
| `origin`   | `https://github.com/CRYOMEN/bifrost.git`     | ✅ allowed |
| `upstream` | `https://github.com/maximhq/bifrost.git`     | ❌ blocked |

`upstream` push URL is set to `DISABLED-no-pushes-to-upstream` so accidental `git push upstream <branch>` fails fast. **Never re-enable it.** We are not contributing back.

Verify any time:
```bash
git remote -v
```

### Branches

| Branch       | Role                                                         | Tracks                  |
|--------------|--------------------------------------------------------------|-------------------------|
| `main`       | Mirror of `upstream/main`. **Never commit here.**            | `upstream/main`         |
| `main-mod`   | Integration line. Our features merged on top of `main`.      | `origin/main-mod`       |
| `feat/*`     | Per-feature work branches. Branched from `main-mod`.         | `origin/feat/*`         |
| `fix/*`      | Bugfix branches for our own additions. Branched from `main-mod`. | `origin/fix/*`     |
| `hotfix/*`   | Emergency fixes against the last deployed tag.               | `origin/hotfix/*`       |

Rule of thumb: **`main` is read-only.** It exists to receive `git pull --ff-only upstream/main`, nothing else.

### Tags

`deploy/YYYY-MM-DD-HHMM` — annotated tags marking snapshots that were deployed to production. Time is in the tag name (24h UTC, no separator) so multiple same-day deploys don't collide. Examples:
- `deploy/2026-05-05-1430` — first deploy of the day
- `deploy/2026-05-05-1715` — same-day redeploy after a fix

Tags are **only** created when an actual deploy happens. They are not housekeeping markers — never tag "just because we merged something" or "as a checkpoint." Wait for the deploy.

**Upstream tags coexist with ours.** `git fetch upstream` brings in upstream's release tags (`v1.5.0-prereleaseN`, `framework/v…`, etc.) and we keep them — they identify upstream releases inside our backup. We deliberately do **not** set `remote.upstream.tagopt = --no-tags`. To list only our deploys: `git tag -l 'deploy/*'`. Never run `git push origin --tags` without thinking — it would mirror upstream's tag set onto the fork (which is fine, just be intentional about it).

---

## Daily workflows

### 1. Sync upstream into `main`

Run this whenever you want to pull the latest upstream changes. Safe to run anytime — `main` only fast-forwards.

```bash
git fetch upstream
git checkout main
git merge --ff-only upstream/main
git push origin main          # mirror to fork (optional but cheap)
```

If `--ff-only` fails, **stop**. It means someone (or some past mistake) committed directly to `main`. Investigate before doing anything else; do not `--no-ff` your way around it.

### 2. Bring upstream changes into `main-mod`

After syncing `main`, fold upstream into our integration line:

```bash
git checkout main-mod
git merge main
# resolve any conflicts (rerere usually replays prior resolutions automatically)
git push origin main-mod
```

If conflicts feel large or risky, branch off first: `git checkout -b chore/sync-upstream-YYYY-MM-DD main-mod`, do the merge there, verify build/tests, then merge back into `main-mod`.

### 3. Start a feature

```bash
git checkout main-mod
git pull --ff-only origin main-mod
git checkout -b feat/<short-kebab-name>
```

Work in small, themed commits. Push early so the fork has a backup:
```bash
git push -u origin feat/<short-kebab-name>
```

### 4. Finish a feature (land into `main-mod`)

```bash
git checkout main-mod
git pull --ff-only origin main-mod
git merge --no-ff feat/<name> -m "Merge feat/<name> into main-mod

<bullet summary of what landed>"
git push origin main-mod
```

`--no-ff` is mandatory — it preserves the feature branch as a visible bubble in `git log --graph`, making it easy to revert one feature without disturbing others.

After merging, the feature branch can stay (cheap) or be deleted (`git branch -d feat/<name>` locally + `git push origin --delete feat/<name>` remotely). Keep it until the next deploy tag if you want a quick revert path.

### 5. Tag a deploy

**Only when an actual deploy is going out.** Generate the timestamp at deploy time, not earlier:

```bash
TS=$(date -u +%Y-%m-%d-%H%M)        # UTC, e.g. 2026-05-05-1430
git checkout main-mod
git pull --ff-only origin main-mod
git tag -a "deploy/$TS" -m "Deploy $TS

<what's in this deploy: features, fixes, upstream sync range>"
git push origin "deploy/$TS"
```

Annotated tags (`-a`) carry the message; lightweight tags do not. Always annotated.

### 6. Rollback to a previous deploy

If a deploy is bad, redeploy the last good tag — do **not** revert commits in a panic.

```bash
git checkout deploy/2026-05-05-1430   # detached HEAD on the known-good snapshot
# rebuild & redeploy from this commit
```

If you need to keep working on `main-mod` while rolled back, the commit history of `main-mod` doesn't change — only what you've deployed does. Fix forward in a `hotfix/*` branch off the bad tag, merge back into `main-mod`, then tag a new `deploy/YYYY-MM-DD-HHMM`.

### 7. Hotfix against the deployed snapshot

```bash
git checkout -b hotfix/<short-name> deploy/<last-good-tag>
# fix
git push -u origin hotfix/<short-name>

# deploy from the hotfix branch, then tag
TS=$(date -u +%Y-%m-%d-%H%M)
git tag -a "deploy/$TS" -m "Hotfix deploy: <summary>"
git push origin "deploy/$TS"

# fold the fix back into main-mod so future deploys carry it
git checkout main-mod
git merge --no-ff hotfix/<short-name>
git push origin main-mod
```

---

## Conflict resolution

`rerere` (reuse recorded resolution) is enabled at clone time:
```bash
git config rerere.enabled true
git config rerere.autoUpdate true
```

This means: the first time you resolve a conflict between two given hunks, git remembers it. Next time the same conflict appears (e.g. re-merging upstream after another change), it auto-resolves. Just run `git status` after a merge — files may already be marked clean.

Verify rerere is on:
```bash
git config --get rerere.enabled
```

Always inspect the auto-resolved hunks before committing — rerere replays your old resolution byte-for-byte, which is wrong if the surrounding code semantics changed.

---

## Recovery: undoing local mistakes

The triple-redundancy from "Why this topology" gives a real safety net. Common screwups and fixes:

**Accidental force-push to `main-mod` / `feat/*`.** Local reflog still has the old HEAD:
```bash
git reflog show main-mod                           # find the old SHA
git push --force-with-lease origin <old-sha>:main-mod
```
Reflog keeps unreachable commits for ~30 days by default. After that, recover from any `feat/*` branches that fed into the lost history (each `feat/*` push captured its tip), or from the most recent `deploy/*` tag.

**Accidental branch deletion on `origin`.** Local branch is intact; just re-push:
```bash
git push -u origin <branch>
```

**Accidental commit on `main`.** `main` is supposed to fast-forward `upstream/main` only. If you committed there, throw the local commits away and resync:
```bash
git checkout main
git reset --hard upstream/main
git push --force-with-lease origin main          # only OK because main is a mirror
```

**Wiped `origin/main-mod` history (worst realistic case).** Local clone still has it. `git push --force-with-lease origin main-mod` from a clean local checkout. If both local and origin lost history, reconstruct from `feat/*` branches + the latest `deploy/*` tag.

The "never force-push to `main-mod`" rule below still stands — these recovery paths are for accidents, not for normal workflow.

---

## Things to NEVER do

- **Never `git push upstream <anything>`.** The push URL is disabled, but don't even try.
- **Never commit to `main`.** It is a one-way mirror of upstream.
- **Never force-push to `main-mod` or any deploy tag.** Recovery is possible via reflog (see above), but it's still the wrong move — fix forward with a new commit instead. Force-push only on private `feat/*` branches that no one else has pulled.
- **Never delete a `deploy/*` tag.** Tags are the only durable record of what was actually shipped. If a tag is wrong, add a new one with a corrected message; don't rewrite.
- **Never use `git rebase` on `main` or `main-mod`.** Solo or not, rebasing branches that have been pushed creates confusion when you switch machines or re-clone. `--no-ff` merges keep the topology readable.
- **Never tag a deploy as a planning step.** Tags follow real deploys, not intent.
- **Never skip hooks (`--no-verify`) or signing flags.** If a hook is failing, fix the underlying issue.
- **Never use date-only deploy tags** (`deploy/2026-05-05`). Always include `HHMM` so a same-day redeploy doesn't collide.

---

## Things we deliberately don't use (and why)

If a future session is tempted to "harden" the setup, read this first — these were considered and rejected for this project's needs:

- **No GitHub branch protection rules on `main` / `main-mod`.** The triple redundancy (local reflog + fork + upstream) already covers every realistic accident. Branch protection adds friction (blocked emergency pushes, GitHub-UI dependencies) without catching anything that isn't already recoverable. If you ever invite a collaborator, revisit.
- **No `remote.upstream.tagopt = --no-tags`.** Upstream's release tags are part of the backup the fork provides. They don't collide with `deploy/*` (different prefix) and `git tag -l 'deploy/*'` filters them out of any view.
- **No CI/CD on this fork.** This is a private working copy; deploys happen out-of-band and are recorded by `deploy/*` tags after the fact.
- **Default branch on `origin` is whatever GitHub set initially** (probably `main`). Switching it to `main-mod` is purely cosmetic — it changes what visitors see and what `git clone` checks out, but doesn't affect any local workflow. Leave it alone unless there's a specific reason to switch.

---

## Quick command reference

```bash
# state of the world
git remote -v
git branch -vv
git log --graph --oneline --decorate -20

# sync upstream into main
git fetch upstream && git checkout main && git merge --ff-only upstream/main

# start feature
git checkout -b feat/<name> main-mod && git push -u origin feat/<name>

# land feature
git checkout main-mod && git merge --no-ff feat/<name> && git push origin main-mod

# deploy tag (UTC timestamp generated at deploy time)
TS=$(date -u +%Y-%m-%d-%H%M)
git tag -a "deploy/$TS" -m "..." && git push origin "deploy/$TS"

# list deploys (newest first)
git tag --sort=-creatordate -l 'deploy/*'
```
