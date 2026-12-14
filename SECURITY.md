# Security

Please report vulnerabilities privately through GitHub: **Security → Report a vulnerability** on this repository. Do not open a public issue.

Include the version (`spotpp version` or the image tag), what you found and how to reproduce it. You will get a reply within a week.

## Design principles

- Secrets (Usenet, download client, Radarr/Sonarr and API credentials) are stored encrypted in the database. The key comes from a Docker secret, never from the database or an environment variable.
- A stored password or API key belongs to the address it was entered for. When that address changes, the secret is removed and has to be entered again, and the test buttons never send a stored secret to another address.
- Passwords are hashed with Argon2id; sessions, API keys and invitation links are stored as hashes.
- Logs never contain query strings, API keys or search terms.
- Everything that comes from Usenet is untrusted:
  - Spot descriptions and comments are shown as plain elements, never as raw HTML, and links only work for http(s).
  - Control characters are removed from titles and names, so they cannot add header lines to your comments or reports.
  - Images are size-limited and decoded at most two at a time.
- Spot++ only contacts:
  - your news server;
  - your own apps (download client, Radarr, Sonarr);
  - GitHub, for the update check (can be switched off);
  - TMDB/TVDB image hosts, for covers in the Radarr/Sonarr choice dialog.

  Images on websites are not fetched unless you allow it: fetching them shows that website your server's IP address.
- The container runs as a non-root user (PUID/PGID; 0 is refused).
- Every build runs `govulncheck` and a start-up test with the hardened container settings below.

## Running Spot++ safely

- **Keep it private.** Do not expose Spot++ or its Newznab API to the internet. Reach it over your own network or a VPN such as WireGuard. Docker opens published ports past the host's firewall, so publish the port only on the address you use (for example `192.168.1.10:8384:8384`, or `127.0.0.1:8384:8384` behind a reverse proxy).
- **Use HTTPS** if you use a reverse proxy, and list it under Settings › Security › Trusted proxies. Over plain HTTP, the session cookie travels unencrypted on your network.
- **Protect the master key.**
  - Keep the secret file outside the data volume.
  - Make it readable only for the PUID user: `chown 1000:1000 spotpp_master_key && chmod 0400 spotpp_master_key`.
  - Without the key, the stored credentials cannot be decrypted.
- **Use the hardened settings** from `docker-compose.yml`:
  - `no-new-privileges`;
  - `cap_drop: [ALL]` with only `CHOWN`, `DAC_OVERRIDE`, `SETUID` and `SETGID`;
  - a memory limit and a process limit.
- **Protect your backups.** They contain the whole database: users, download history, encrypted credentials. Keep the backup location readable only for you.
- **Use TLS to your news server** (port 563 or 443). It is the default.
