# Security policy

Please report vulnerabilities privately through GitHub's **Report a vulnerability** button
(Security → Advisories) on this repository. Do not open a public issue for security problems.

Include the affected version (`blacktunnel version`), your OS, and steps to reproduce. We aim to reply
within 7 days.

Supported versions: the latest release.

Security properties of the client:
- Auth tokens are entered with hidden input and never printed or logged. They are stored in the config file in your
  user profile (mode 0600 on Linux and macOS; on Windows, protected by your user profile folder permissions).
- Only loopback destinations are forwarded.
- The local control API used by `list` and `stop` listens on loopback and requires a random 256-bit secret.
