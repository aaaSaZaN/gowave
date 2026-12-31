# Security Policy

## Reporting a vulnerability

[Report a vulnerability privately on GitHub](https://github.com/gowave-labs/gowave/security/advisories/new).
Please keep the details out of public issues, discussions, and pull requests
until you and the maintainers have coordinated disclosure.

Include as much of the following as you can:

- The affected Gowave version, image tag or digest, or commit SHA.
- The affected component, endpoint, or dashboard action and any required
  permissions or configuration.
- Steps to reproduce the issue with test data, what you expected, and what
  happened instead.
- The potential impact, including who could exploit the issue and whose data
  or access could be affected.

Redact secrets and personal data from requests, logs, and screenshots. In particular, remove
`APP_SECRET`, API tokens, session cookies, subscription URLs, and private keys.

## Supported versions

Security fixes target the [latest stable release](https://github.com/gowave-labs/gowave/releases/latest).
Backports to older releases are not guaranteed. If you found the issue in an
older version, a release candidate, or a development build, please report it
even if you cannot test the latest release.

## Coordinated disclosure

Use the private report to discuss reproduction steps, possible fixes, and
disclosure timing with the maintainers. If you suspect active exploitation,
flag it at the top of the report.
