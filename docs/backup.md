# Backup and restore

There are three things, for three different needs:

| | What it takes | Restores | Where |
|---|---|---|---|
| **Full backup** | headscale's database, private keys and config; Head-Control's data; the compose file and `.env` | everything — machines stay registered, keys stay valid | a script on the server |
| **Head-Control's own data** | audit log, policy and DNS record history, key labels, rule names | that history, into any Head-Control | Settings → Backup |
| **Readable export** | users, machines, policy, key lists, DNS records, history — as plain files | nothing; it is a record to read | Settings → Backup |

Why the full backup is a script and not a button: a machine's registration depends on headscale's
private key, and headscale stores the secrets of its keys only as hashes. Neither can be read
through headscale's API. Only a copy of headscale's own files brings a tailnet back as it was, and
Head-Control, inside its container, cannot reach those files.

## Full backup

The script is [`deploy/backup/head-control-backup.sh`](../deploy/backup/head-control-backup.sh).
It needs `bash`, `tar` and, for encryption, `gpg` (package `gnupg`), which most servers have.

```bash
curl -fsSLO https://raw.githubusercontent.com/Panagiotis1226/Head-Control/main/deploy/backup/head-control-backup.sh
chmod +x head-control-backup.sh

sudo ./head-control-backup.sh
```

Run like that, without anything after its name, it asks what you want to do — make a backup, see
what a backup would take, look into a backup file, restore one — and then asks the few things it
needs: where to write the file, which other containers to take along, a passphrase. At the end it
prints the command that does the same again without questions, for a scheduled backup.

The same steps as commands:

```bash
sudo ./head-control-backup.sh plan                      # what would be taken; changes nothing
sudo ./head-control-backup.sh backup --out /root/backups
sudo ./head-control-backup.sh list FILE
sudo ./head-control-backup.sh restore FILE
```

`./head-control-backup.sh help` is one screen; `help backup`, `help restore`, `help examples` and
`help all` go into detail.

It finds the container headscale runs in and the one Head-Control runs in by their images, whatever
they are called (failing that, a systemd service named `headscale`), lists what it will copy, asks
for a passphrase, and writes one file: `head-control-backup-<host>-<time>.tar.gz.gpg`.

If it finds none, or more than one, name them:

```bash
sudo ./head-control-backup.sh backup --out /root/backups \
     --headscale-container headscale --head-control-container head-control-head-control-1
```

Other containers that belong to the installation, such as a reverse proxy, are taken along with
`--container NAME` (repeatable): their volumes, mounted files and compose file.

```bash
sudo ./head-control-backup.sh backup --out /root/backups --container caddy
```

What goes into the archive:

- **headscale in Docker** — every volume and bind mount of the container: the database, the
  private keys, `config.yaml`, a policy file, DNS records.
- **headscale installed as a service** — `/etc/headscale` and `/var/lib/headscale`, plus any
  database, key or other file the config names outside those two.
- **Head-Control** — its data volume or directory.
- **compose** — for containers started by Docker Compose, the compose file(s) and `.env`.
- **other containers** named with `--container` — the same as for headscale: every volume and bind
  mount.
- anything you add with `--include PATH`, for example the config of a reverse proxy that is
  installed without Docker: `--include /etc/caddy/Caddyfile`.

Headscale and Head-Control are stopped for the few seconds the copy takes, so the databases are
consistent, and started again before the archive is compressed. Other containers are copied while
they run, since stopping a reverse proxy or a VPN client could cut the connection you are working
over; after a restore they are restarted so they take the restored files. Machines that are connected stay connected during
that time. `--no-stop` copies while they run; such a copy usually works but is not guaranteed.

The Docker images themselves are not copied: they are pulled again by the version the compose file
names, and the archive records which image each container ran.

### The passphrase

An archive holds headscale's private key and whatever is in `.env`. It is therefore encrypted
(AES-256, with gpg) unless you pass `--no-encrypt`. **Without the passphrase an archive cannot be
restored**, so keep it somewhere else than the archive.

For a scheduled backup, put the passphrase in a file only root can read:

```bash
sudo install -m 600 /dev/null /root/.head-control-backup-passphrase
sudoedit /root/.head-control-backup-passphrase        # one line

# /etc/cron.d/head-control-backup — every night at 03:17
17 3 * * * root /usr/local/bin/head-control-backup.sh backup --out /root/backups --passphrase-file /root/.head-control-backup-passphrase
```

Copy the archives off the server; a backup that only exists on the machine it protects is lost with
it. Old archives are not removed by the script.

### Looking into an archive

```bash
sudo ./head-control-backup.sh list /root/backups/head-control-backup-…tar.gz.gpg
```

### Restore

```bash
sudo ./head-control-backup.sh restore /root/backups/head-control-backup-…tar.gz.gpg
```

It shows what the archive holds and where each part will go, and asks before it changes anything.
Then it stops the services, puts the files back with their owners and permissions, and starts the
services.

**Nothing is deleted.** What is on disk before a restore is moved aside as
`NAME.before-restore-<time>` and listed at the end. When everything works, remove those.

`--only headscale`, `--only head-control`, `--only compose` restore one part.

### Restore on a new server

1. Install Docker (or headscale, if it was installed as a service), copy the archive and the script
   over.
2. `sudo ./head-control-backup.sh restore ARCHIVE`. Volumes are created with their old names,
   files return to their old paths, the compose file and `.env` to their old directory.
3. Create the containers: the script prints the line, `cd <directory> && docker compose up -d`.
4. Point the DNS name of headscale (`server_url`) at the new server.

The machines of the tailnet find the server by that name and carry on: they are still registered,
because the restored headscale has the same private key and the same database. Tested with a real
Tailscale client: after everything on the server was deleted and restored, it was online again
within seconds, without logging in.

### Other setups

```bash
# headscale as a systemd service with files in other places
sudo ./head-control-backup.sh backup --headscale systemd:headscale \
     --headscale-path /opt/headscale/etc --headscale-path /opt/headscale/data

# neither Docker nor systemd: say how to stop and start it
sudo ./head-control-backup.sh backup --headscale cmd --headscale-path /srv/headscale \
     --headscale-stop-cmd 'rc-service headscale stop' --headscale-start-cmd 'rc-service headscale start'

# headscale on another machine: back up only Head-Control here
sudo ./head-control-backup.sh backup --headscale none
```

**PostgreSQL.** If headscale's config names a PostgreSQL database, that database is not in
headscale's files and the script stops and says so. Dump it yourself and add the dump:

```bash
pg_dump -Fc headscale > /root/headscale.pgdump
sudo ./head-control-backup.sh backup --database-external --include /root/headscale.pgdump
```

After a restore, load the dump with `pg_restore` before starting headscale.

`./head-control-backup.sh help all` lists every option.

### Only restore archives you made

A restore writes files as root to the paths the archive names. The script shows those paths before
it starts; do not restore an archive from someone you do not trust.

## Head-Control's own data

**Settings → Backup → Download backup** gives one file, `head-control-backup-<time>.db`: the audit
log, the policy history, the DNS record history, key labels, the names and on/off state of rules in
ACLs Beta, and the registration history. It holds no passwords, no keys and no login sessions.

**Restore from a backup…** takes such a file. Head-Control first says what the file holds, then,
after you confirm, replaces its history with the file's — all of it or, if anything fails, none of
it. You stay logged in. Headscale is not touched: machines, users, keys and the policy in force
stay as they are. To put an old policy back in force, restore the history, open Access Controls,
and load the version you want from the History list there.

Use it to move Head-Control to another server, or to keep its history when you rebuild it. The
full backup above contains the same data, so you do not need both for the same purpose.

## Readable export

**Settings → Backup → Download export (ZIP)** gives plain files:

```
README.txt
head-control.json                 versions, when the export was made
headscale/users.json
headscale/machines.json
headscale/policy.hujson           the policy, comments included
headscale/auth-keys.json          names and dates; never the secrets
headscale/api-keys.json
headscale/oauth-clients.json
headscale/tags.json
headscale/config.yaml             what headscale runs with; it redacts its secrets
headscale/dns-records.json        if DNS records are managed here
head-control/audit-log.json
head-control/policy-history/…     every stored version of the policy
head-control/key-labels.json
head-control/rule-names.json
head-control/registrations.json
```

It is for looking something up, comparing two points in time, or rebuilding by hand. It cannot be
restored.
