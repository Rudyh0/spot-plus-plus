# Security

Please report vulnerabilities privately through GitHub: **Security → Report a vulnerability** on this repository. Do not open a public issue.

Include the version (`spotpp version` or the image tag), what you found and how to reproduce it. You will get a reply within a week.

## Design principles

- Secrets (Usenet, download client and API credentials) are stored encrypted in the database. The key comes from a Docker secret, never from the database or an environment variable.
- Passwords are hashed with Argon2id; API keys are stored as hashes.
- Logs never contain query strings, API keys or search terms.
- The container runs as a non-root user.
